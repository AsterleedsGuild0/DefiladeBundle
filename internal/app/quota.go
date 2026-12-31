package app

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type apiUsage struct {
	remaining, limit int64
	reset            time.Time
}

type apiQuotas struct {
	token, anonymous apiUsage
}

type quotaState struct {
	err                          *quotaError
	fallbackUsed, fallbackFailed bool
}

// Decide authentication and quota together. A late primary-limit response
// cannot undo a secondary limit, which applies to both credentials.
func (n *network) apiLimit(req *http.Request, repo string) *quotaError {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.secondaryQuota.err != nil {
		return n.secondaryQuota.err
	}
	if n.tokenNotice != "" || n.repoDenied[repo] != "" {
		req.Header.Del("Authorization")
	}
	if req.Header.Get("Authorization") != "" {
		return n.tokenQuota.err
	}
	return n.anonymousQuota.err
}

func (n *network) quotaFor(q *quotaError) *quotaState {
	if q.secondary {
		return &n.secondaryQuota
	}
	if q.token {
		return &n.tokenQuota
	}
	return &n.anonymousQuota
}

func (n *network) recordRefusal(repo string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var q *quotaError
	switch {
	case errors.As(err, &q):
		state := n.quotaFor(q)
		// Concurrent failures report one deterministic example per limit.
		if state.err == nil || q.detail < state.err.detail {
			state.err = q
		}
	case errors.Is(err, authFailed):
		if reason := err.Error(); n.tokenNotice == "" || reason < n.tokenNotice {
			n.tokenNotice = reason
		}
	case repo != "" && errors.Is(err, accessDenied):
		if n.repoDenied == nil {
			n.repoDenied = make(map[string]string)
		}
		n.repoDenied[repo] = err.Error()
	default:
		n.probeDetail = err.Error()
	}
}

func (n *network) recordFallback(q *quotaError, success bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	state := n.quotaFor(q)
	if success {
		state.fallbackUsed = true
	} else {
		state.fallbackFailed = true
	}
}

func (u apiUsage) current() bool {
	left := time.Until(u.reset)
	return left > 0 && left < 24*time.Hour
}

// A missing or malformed count must not look like an exhausted quota.
func quotaNumber(h http.Header, name string) int64 {
	values := h.Values(name)
	if len(values) != 1 {
		return -1
	}
	v, e := strconv.ParseUint(values[0], 10, 63)
	if e != nil {
		return -1
	}
	return int64(v)
}

// Only trust responses if the entire redirect chain stayed on the API.
func githubAPIChain(req *http.Request) bool {
	for ; req != nil; req = req.Response.Request {
		if req.URL == nil || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" || req.URL.User != nil {
			return false
		}
		if req.Response == nil {
			return true
		}
	}
	return false
}

func (n *network) observeQuota(r *http.Response) {
	if !githubAPIChain(r.Request) {
		return
	}
	if resource := r.Header.Values("X-RateLimit-Resource"); len(resource) != 1 || resource[0] != "core" {
		return
	}
	remaining := quotaNumber(r.Header, "X-RateLimit-Remaining")
	switch r.StatusCode {
	case http.StatusOK, http.StatusNotModified:
	case http.StatusForbidden, http.StatusTooManyRequests:
		if remaining != 0 {
			return
		}
	default:
		return
	}
	limit := quotaNumber(r.Header, "X-RateLimit-Limit")
	reset := quotaNumber(r.Header, "X-RateLimit-Reset")
	if limit <= 0 || remaining < 0 || remaining > limit || reset <= 0 {
		return
	}
	u := apiUsage{remaining, limit, time.Unix(reset, 0)}
	if !u.current() {
		return
	}
	// Use the request that produced the response, not the token left after a retry.
	auth := r.Request.Header.Values("Authorization")
	usage := &n.usage.anonymous
	switch len(auth) {
	case 0:
	case 1:
		token, ok := strings.CutPrefix(auth[0], "Bearer ")
		if !ok || token == "" || tokenIssue(token) != "" {
			return
		}
		usage = &n.usage.token
	default:
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	// Responses from the same window can arrive out of order.
	if u.reset.After(usage.reset) || u.reset.Equal(usage.reset) && u.remaining < usage.remaining {
		*usage = u
	}
}

func (u apiUsage) text(mode string) string {
	if !u.current() {
		return ""
	}
	return fmt.Sprintf("GitHub API（%s）剩余 %d/%d，%s 重置", mode, u.remaining, u.limit, u.reset.Local().Format("15:04"))
}

func (n *network) quotaText() string {
	n.mu.Lock()
	usage := n.usage
	n.mu.Unlock()
	token := usage.token.text("令牌")
	anonymous := usage.anonymous.text("匿名")
	if token == "" {
		return anonymous
	}
	if anonymous == "" {
		return token
	}
	return token + "\n" + anonymous
}
