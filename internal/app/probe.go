package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Only legacy snapshots have a shared timestamp and no per-result times.
// Once a single route has been retested, zero times still mean unknown.
func legacyProbeTime(c transport.Settings) time.Time {
	for _, v := range c.Timings {
		if !v.At.IsZero() {
			return time.Time{}
		}
	}
	return c.TimingsAt
}

func (a *desktop) measureRoutes(ctx context.Context, n *network, route string) (func(), string, error) {
	res := n.measure(ctx, route)
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if len(res) == 0 {
		return nil, "", errors.New("测速线路不存在或不可用")
	}
	completed := time.Now()
	for key, v := range res {
		v.At = completed
		res[key] = v
	}

	label := "全部线路"
	if route == transport.Only {
		label = officialLabel(n.cfg)
	} else if route == transport.OfficialDirect {
		label = route
	} else if route != "" {
		for i, m := range n.cfg.Mirrors {
			if m.Name == route {
				label = probeMirrorLabel(route, i)
				break
			}
		}
	}
	level, summary := probeSummary(res)
	if asset := res[route+"/release"]; route != "" && asset.MS > 0 {
		summary = "附件 " + asset.Latency(true) + " · 快测均速 " + asset.AverageRate() + " · " + summary
	}
	if level != "成功" {
		summary = probeFailureSummary(probeFailures(res, n.cfg)) + " · " + summary
	}
	if !strings.HasPrefix(summary, label+" · ") {
		summary = label + " · " + summary
	}
	notices := n.notices()
	if n.probeDetail != "" {
		notices = append(notices, n.probeDetail)
	}
	_, measuredAPI := res["api"]
	var quota string
	if measuredAPI {
		quota = strings.TrimSpace(strings.Join(notices, "\n") + "\n" + n.quotaText())
	}
	if len(notices) > 0 {
		if level == "成功" {
			level = "提示"
		}
		summary += "；" + strings.Join(notices, "；")
	}

	return func() {
		c := a.cfg
		if route != "" {
			// Carry other rows into the fresh map only after summarizing this run.
			legacy := legacyProbeTime(c)
			release, raw := route+"/release", route+"/raw"
			for key, v := range c.Timings {
				if key == release || key == raw || measuredAPI && key == "api" {
					continue
				}
				if v.At.IsZero() {
					v.At = legacy
				}
				res[key] = v
			}
		}
		c.Timings, c.TimingsAt = res, completed
		if !a.save(c) {
			a.record("线路测速", "失败", label+" · 测速结果保存失败，仍显示上次结果")
			return
		}
		if measuredAPI {
			a.probeQuota = quota
		}
		a.probeRevision.Set(a.probeRevision.Peek() + 1)
		a.record("线路测速", level, summary)
	}, "", nil
}

func probeSummary(results map[string]transport.Measurement) (level, summary string) {
	good, failed := 0, 0
	for _, v := range results {
		if v.Err != "" {
			failed++
		} else if v.MS > 0 {
			good++
		}
	}
	level = "成功"
	summary = fmt.Sprintf("测速完成 · 成功 %d 项，失败 %d 项", good, failed)
	if failed > 0 {
		level = "提示"
		if good == 0 {
			level = "失败"
		}
	}
	return level, summary
}

// Mirror names also appear in single-line status and log messages.
var probeMirrorName = regexp.MustCompile(`^[\pL\pM\pN ._()（）·-]+$`)

func probeMirrorLabel(name string, index int) string {
	if !probeMirrorName.MatchString(name) || githubCredential.MatchString(name) {
		return fmt.Sprintf("镜像 %d", index+1)
	}
	return name
}

func probeFailures(results map[string]transport.Measurement, cfg transport.Settings) []string {
	pending := make(map[string]string)
	for key, v := range results {
		if v.Err != "" {
			pending[key] = historicalProbeText(probeReason(v.Err))
		}
	}
	if len(pending) == 0 {
		return nil
	}

	failures := make([]string, 0, len(pending))
	add := func(key, label string) {
		if reason, ok := pending[key]; ok {
			failures = append(failures, label+"："+reason)
			delete(pending, key)
		}
	}
	route := func(name, label string) {
		add(name+"/release", label+" · 附件")
		add(name+"/raw", label+" · Raw")
	}
	add("api", "官方 API")
	route(transport.OfficialDirect, transport.OfficialDirect)
	route(transport.Only, officialLabel(cfg))
	for i, m := range cfg.Mirrors {
		if len(pending) == 0 {
			break
		}
		route(m.Name, probeMirrorLabel(m.Name, i))
	}

	// Saved keys may refer to removed mirrors or contain private URLs.
	known := len(failures)
	for key, reason := range pending {
		label := "未知测速项"
		switch {
		case strings.HasSuffix(key, "/release"):
			label = "未列出的镜像 · 附件"
		case strings.HasSuffix(key, "/raw"):
			label = "未列出的镜像 · Raw"
		}
		failures = append(failures, label+"："+reason)
	}
	slices.Sort(failures[known:])
	return failures
}

func probeFailureSummary(failures []string) string {
	if len(failures) == 0 {
		return ""
	}
	first, _, _ := strings.Cut(failures[0], "，")
	if len(failures) == 1 {
		return first
	}
	return fmt.Sprintf("%s（另有 %d 项失败）", first, len(failures)-1)
}

const proxyTLSEOF = "代理 TLS 握手提前关闭（EOF）"

var errProxyTLS = errors.New(proxyTLSEOF + "，请检查节点和 DNS")

// Only locally composed messages may bypass the legacy string filter.
type requestFailure string

func (e requestFailure) Error() string { return string(e) }

func probeError(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var networkErr net.Error
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	var quota *quotaError
	var failure requestFailure
	switch {
	case errors.As(err, &quota):
		return quota.summary()
	case errors.As(err, &failure):
		return failure.Error()
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
		return "请求超时"
	case errors.As(err, &dns):
		return "域名解析失败"
	case errors.As(err, &cert):
		return "TLS 证书验证失败"
	case errors.Is(err, transport.ErrHTTPProxyAuth):
		return transport.ErrHTTPProxyAuth.Error()
	case errors.Is(err, transport.ErrSOCKSAuth):
		return transport.ErrSOCKSAuth.Error()
	case errors.Is(err, errProxyTLS):
		return errProxyTLS.Error()
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "连接提前关闭（EOF）"
	case errors.As(err, &syntax), errors.As(err, &field):
		return "版本信息格式错误"
	}
	return probeReason(err.Error())
}

var probeHTTPStatus = regexp.MustCompile(`\bHTTP [1-5][0-9]{2}\b`)
var probeQuota = regexp.MustCompile(`^(HTTP (403|429)：)?GitHub API (限额已用完|触发次级限流)，(请稍后重试|请在 ([01][0-9]|2[0-3]):[0-5][0-9] 后重试|([01][0-9]|2[0-3]):[0-5][0-9] 恢复)$`)

// Older settings may contain raw request errors, including URLs and response headers.
func probeReason(reason string) string {
	// Old proxy errors included advice to switch protocols, even on SOCKS5.
	if strings.Contains(reason, proxyTLSEOF) {
		return errProxyTLS.Error()
	}
	if reason == "EOF" || reason == "unexpected EOF" || strings.HasSuffix(reason, "：EOF") || strings.HasSuffix(reason, ": EOF") {
		return "连接提前关闭（EOF）"
	}
	switch reason {
	case "已取消", "请求超时", "域名解析失败", "TLS 证书验证失败", "连接提前关闭（EOF）", "版本信息格式错误",
		transport.ErrSOCKSAuth.Error(),
		"附件响应编码异常", "附件格式与发布包不符", "附件分段范围不符",
		"官方 API 不可用", fallbackUnavailable, "暂无兼容附件", "缺少可信 SHA256", "版本列表过长", "元数据响应异常", "文件过大", badHash.Error():
		return reason
	}
	if probeQuota.MatchString(reason) {
		return reason
	}
	if status := probeHTTPStatus.FindString(reason); status != "" {
		switch {
		case status == "HTTP 401":
			return status + "：认证失败"
		case status == "HTTP 407":
			return transport.ErrHTTPProxyAuth.Error()
		case strings.Contains(reason, "配额已用尽"):
			return status + "：API 配额已用尽"
		case strings.Contains(reason, "次级限流"):
			return status + "：触发次级限流"
		case status == "HTTP 403":
			return status + "：访问受限"
		case status == "HTTP 429":
			return status + "：请求过于频繁"
		}
		return status
	}
	return "请求失败，请检查网络或代理设置"
}
