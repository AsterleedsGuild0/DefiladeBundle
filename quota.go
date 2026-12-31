package main

import (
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
	switch len(auth) {
	case 0:
		n.usage.anonymous = u
	case 1:
		if token, ok := strings.CutPrefix(auth[0], "Bearer "); ok && token != "" && tokenIssue(token) == "" {
			n.usage.token = u
		}
	}
}

func (u apiUsage) text(mode string) string {
	if !u.current() {
		return ""
	}
	return fmt.Sprintf("GitHub API（%s）剩余 %d/%d，%s 重置", mode, u.remaining, u.limit, u.reset.Local().Format("15:04"))
}

func (n *network) quotaText() string {
	token := n.usage.token.text("令牌")
	anonymous := n.usage.anonymous.text("匿名")
	if token == "" {
		return anonymous
	}
	if anonymous == "" {
		return token
	}
	return token + "\n" + anonymous
}
