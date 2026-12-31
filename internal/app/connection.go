package app

import (
	"context"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"net/http"
	"strings"
	"sync"
)

type connectionReport struct {
	anonymous, token     string
	anonymousOK, tokenOK bool
}

// Each line starts with a short verdict; keep quota details out of the log.
func (r connectionReport) summary() (level, message string) {
	message, _, _ = strings.Cut(r.anonymous, " · ")
	if r.token != "" {
		verdict, _, _ := strings.Cut(r.token, " · ")
		message += "；" + verdict
	}
	switch {
	case r.anonymousOK && (r.token == "" || r.tokenOK):
		level = "成功"
	case r.anonymousOK || r.tokenOK:
		level = "提示"
	default:
		level = "失败"
	}
	return level, message
}

func (n *network) checkConnection(ctx context.Context) connectionReport {
	var r connectionReport
	if ctx.Err() != nil {
		return r
	}
	var wg sync.WaitGroup
	if token := n.cfg.Token; token != "" {
		if issue := tokenIssue(token); issue != "" {
			r.token, _, _ = strings.Cut(issue, "。")
			r.token += " · 未发送"
		} else {
			wg.Go(func() {
				r.token, r.tokenOK = n.tokenConnection(ctx)
			})
		}
	}
	r.anonymous, r.anonymousOK = n.anonymousConnection(ctx)
	wg.Wait()
	return r
}

func (n *network) anonymousConnection(ctx context.Context) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI, nil)
	if err != nil {
		return "匿名连接失败 · 无法创建请求", false
	}
	req.Header.Set("User-Agent", platform.Manager+"/"+version)
	client := *n.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err := n.send(ctx, &client, req)
	if err != nil {
		return "匿名连接失败 · " + probeError(err), false
	}
	defer r.Body.Close()
	if !githubAPIChain(r.Request) {
		return "匿名连接失败 · 未收到 GitHub 官方 API 的响应", false
	}
	n.observeQuota(r)
	switch r.StatusCode {
	case http.StatusOK:
		return "匿名连接正常" + n.connectionQuota(false, nil), true
	case http.StatusUnauthorized:
		return "匿名访问受限 · API 可达，HTTP 401：要求认证", false
	case http.StatusForbidden, http.StatusTooManyRequests:
		if q, ok := n.refused(r, false).(*quotaError); ok {
			return "匿名访问受限 · API 可达，" + n.connectionQuota(false, q), false
		}
		return "匿名访问受限 · API 可达，HTTP 403", false
	default:
		return fmt.Sprintf("匿名连接失败 · HTTP %d", r.StatusCode), false
	}
}

func (n *network) tokenConnection(ctx context.Context) (string, bool) {
	err := n.verifyToken(ctx)
	var q *quotaError
	switch {
	case err == nil:
		return "令牌有效" + n.connectionQuota(true, nil), true
	case errors.As(err, &q):
		return "令牌访问受限 · " + n.connectionQuota(true, q), false
	case errors.Is(err, authFailed):
		return "令牌认证失败 · HTTP 401", false
	case errors.Is(err, accessDenied):
		return "令牌访问受限 · HTTP 403", false
	default:
		return "令牌验证失败 · " + probeError(err), false
	}
}

// Only show validated counters and local reasons, never the response body.
func (n *network) connectionQuota(token bool, q *quotaError) string {
	n.mu.Lock()
	u := n.usage.anonymous
	if token {
		u = n.usage.token
	}
	n.mu.Unlock()
	var text string
	if q != nil {
		reason := "限额已用完"
		if q.secondary {
			reason = "次级限流"
		}
		text = fmt.Sprintf("HTTP %d：%s", q.status, reason)
	}
	if u.current() {
		text += fmt.Sprintf(" · 剩余 %d/%d，%s 重置", u.remaining, u.limit, u.reset.Local().Format("15:04:05"))
	} else if q != nil {
		if (apiUsage{reset: q.Reset}).current() {
			text += "，" + q.Reset.Local().Format("15:04:05") + " 后重试"
		} else {
			text += "，请稍后重试"
		}
	}
	return text
}
