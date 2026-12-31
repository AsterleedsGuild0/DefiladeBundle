package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"github.com/egoist/mygo"
	"golang.org/x/mod/semver"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

const githubAPI = "https://api.github.com/"
const tokenKey = "github-token"

// The form is prefilled without permissions: public releases need none.
const tokenPage = "https://github.com/settings/personal-access-tokens/new?name=Defilade+MOD+Manager&description=Read+public+releases.+No+permissions+needed.&expires_in=366"

// Recognize the format, not validity. Only GitHub can verify a fine-grained PAT.
var fineGrainedPAT = regexp.MustCompile(`^github_pat_[A-Za-z0-9_]+$`)

func tokenIssue(token string) string {
	switch {
	case token == "" || fineGrainedPAT.MatchString(token):
		return ""
	case strings.HasPrefix(token, "ghp_"):
		return "不支持旧版令牌（Classic）。请点击「创建细粒度令牌」更换，或清空后匿名使用。"
	default:
		return "令牌格式不正确。请粘贴以 github_pat_ 开头的细粒度令牌，或点击「创建细粒度令牌」。"
	}
}

const authFailed requestFailure = "HTTP 401：GitHub 令牌认证失败，请检查令牌是否填错、过期或已撤销"
const accessDenied requestFailure = "HTTP 403：GitHub 访问受限"

// Only an authenticated 200 from /user verifies a token. Never read or cache the profile.
func (n *network) verifyToken(ctx context.Context) error {
	if n.cfg.Token == "" {
		return requestFailure("请先填写 Fine-grained PAT")
	}
	if issue := tokenIssue(n.cfg.Token); issue != "" {
		return requestFailure(issue)
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+"user", nil)
	if e != nil {
		return requestFailure("无法创建令牌验证请求")
	}
	req.Header.Set("User-Agent", platform.Manager+"/"+version)
	req.Header.Set("Authorization", "Bearer "+n.cfg.Token)
	client := *n.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, e := n.send(ctx, &client, req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return requestFailure(probeError(e))
	}
	defer r.Body.Close()
	if !githubAPIChain(r.Request) {
		return requestFailure("令牌验证未收到 GitHub 官方 API 的响应，请检查网络或代理设置")
	}
	n.observeQuota(r)
	if r.StatusCode != http.StatusOK {
		return n.refused(r, true)
	}
	return nil
}

// A limit still applies when GitHub does not specify a recovery time.
type quotaError struct {
	Reset     time.Time
	status    int
	token     bool
	secondary bool
	detail    string
}

func (e *quotaError) Error() string {
	return e.summary() + e.detail
}

func (e *quotaError) summary() string {
	msg := fmt.Sprintf("HTTP %d：GitHub API ", e.status)
	if e.secondary {
		msg += "触发次级限流"
	} else {
		msg += "限额已用完"
	}
	if e.Reset.IsZero() {
		return msg + "，请稍后重试"
	}
	return msg + "，请在 " + e.Reset.Local().Format("15:04") + " 后重试"
}

// Only read failed API responses. Keep the cause separate so measurements
// can persist a local summary without copying server text into settings.
func (n *network) refused(r *http.Response, token bool) error {
	message, info := n.githubDetail(r)
	detail := " · " + info
	if message != "" {
		detail += " · " + message
	}
	var reason requestFailure
	switch r.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests:
		lower := strings.ToLower(message)
		secondary := strings.Contains(lower, "secondary rate limit") || strings.Contains(lower, "abuse detection mechanism")
		primary := quotaNumber(r.Header, "X-RateLimit-Remaining") == 0 || strings.Contains(lower, "api rate limit exceeded")
		if primary || secondary || r.StatusCode == http.StatusTooManyRequests || r.Header.Get("Retry-After") != "" {
			q := &quotaError{status: r.StatusCode, token: token, secondary: secondary || !primary, detail: detail}
			if at := quotaNumber(r.Header, "X-RateLimit-Reset"); primary && at > 0 {
				q.Reset = time.Unix(at, 0)
			} else if wait := quotaNumber(r.Header, "Retry-After"); wait >= 0 && wait < 86400 {
				q.Reset = time.Now().Add(time.Duration(wait) * time.Second)
			} else if at, e := http.ParseTime(r.Header.Get("Retry-After")); e == nil {
				q.Reset = at
			}
			return q
		}
		reason = "HTTP 403：GitHub 匿名访问受限"
		if token {
			reason = accessDenied
		}
	case http.StatusUnauthorized:
		reason = "HTTP 401：GitHub 要求认证，请在「网络设置」填写 Fine-grained PAT"
		if token {
			reason = authFailed
		}
	default:
		reason = requestFailure(fmt.Sprintf("GitHub API HTTP %d", r.StatusCode))
	}
	return fmt.Errorf("%w%s", reason, detail)
}
func releasesURL(repo string, page int) string {
	return fmt.Sprintf("%srepos/%s/releases?per_page=100&page=%d", githubAPI, repo, page)
}

// withoutAPI combines the stored release list with the latest release page. Neither costs API quota.
func (n *network) withoutAPI(ctx context.Context, m mod) candidate {
	var prev cached
	var list []release
	if storage.LoadJSON(cacheFile(releasesURL(m.Repo, 1)), &prev) == nil {
		_ = json.Unmarshal(prev.Body, &list)
	}
	best := choose(m, list)
	if c := n.published(ctx, m); semver.Compare(c.Version, best.Version) > 0 {
		best = c
	}
	return best
}

// published finds the latest full release through the file names in its SHA256SUMS.txt.
func (n *network) published(ctx context.Context, m mod) candidate {
	base := "https://github.com/" + m.Repo + "/releases/"
	b, e := n.metadata(ctx, base+"latest/download/SHA256SUMS.txt")
	if e != nil {
		return candidate{}
	}
	prefix, suffix, _ := strings.Cut(m.Archive, "{tag}")
	for line := range strings.Lines(string(b)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || !storage.ValidHash(fields[0]) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		rest, starts := strings.CutPrefix(name, prefix)
		tag, ends := strings.CutSuffix(rest, suffix)
		if starts && ends && validTag(tag) && (m.AllowPrerelease || semver.Prerelease(tag) == "") {
			return candidate{Version: tag, Name: name, URL: base + "download/" + tag + "/" + name, Hash: fields[0]}
		}
	}
	return candidate{}
}

const fallbackUnavailable = "发布页和本地缓存均未提供可用版本"

// Report each denied repository once, even across multiple release pages.
func (n *network) notices() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, repo := range slices.Sorted(maps.Keys(n.repoDenied)) {
		out = append(out, n.repoDenied[repo]+"；仅此仓库改用匿名请求")
	}
	if n.tokenNotice != "" {
		out = append(out, n.tokenNotice+"；本轮改用匿名请求，可在「网络设置」更换或清除令牌")
	}
	for _, state := range []*quotaState{&n.anonymousQuota, &n.tokenQuota, &n.secondaryQuota} {
		q := state.err
		if q == nil {
			continue
		}
		msg := q.Error()
		switch {
		case state.fallbackUsed && state.fallbackFailed:
			msg += "，仅部分项目能从发布页或本地缓存取得可用版本"
		case state.fallbackUsed:
			msg += "，已改用发布页或本地缓存的版本信息"
		case state.fallbackFailed:
			msg += "，" + fallbackUnavailable
		}
		if n.cfg.Token == "" && !q.secondary {
			msg += "，可在「网络设置」填写 Fine-grained PAT 提高限额"
		}
		out = append(out, msg)
	}
	return out
}

// storeSecret keeps value in the system credential store; an empty value removes it.
func storeSecret(key, value string) error {
	if value != "" {
		return mygo.Secrets.Set(key, []byte(value))
	}
	if e := mygo.Secrets.Delete(key); !errors.Is(e, errors.ErrUnsupported) {
		return e
	}
	return nil // Without a credential store there is nothing to remove.
}
