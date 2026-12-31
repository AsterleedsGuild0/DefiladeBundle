package main

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type apiUsage struct {
	remaining, limit int64
	reset            time.Time
	token            bool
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

func (n *network) observeQuota(r *http.Response) {
	// A mirror redirecting to the API must not replace the token's quota with its anonymous result.
	for req := r.Request; ; req = req.Response.Request {
		if req == nil || req.URL == nil || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
			return
		}
		if req.Response == nil {
			break
		}
	}
	// A rejected token may be retried anonymously. Never carry its figures into the retry.
	n.usage = apiUsage{}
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
	n.usage = apiUsage{remaining, limit, time.Unix(reset, 0), r.Request.Header.Get("Authorization") != ""}
}

func (n *network) quotaText() string {
	u := n.usage
	if left := time.Until(u.reset); left <= 0 || left >= 24*time.Hour {
		return ""
	}
	mode := "匿名"
	if u.token {
		mode = "令牌"
	}
	return fmt.Sprintf("GitHub API（%s）剩余 %d/%d，%s 重置", mode, u.remaining, u.limit, u.reset.Local().Format("15:04"))
}
