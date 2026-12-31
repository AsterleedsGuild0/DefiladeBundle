package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// A response may echo credentials other than the currently configured ones.
var githubCredential = regexp.MustCompile(`(?i)(?:github_pat|gh[pousr])_[a-z0-9_]+` +
	`|\b(?:bearer|basic)\s+["']?[^\s,;"']+` +
	`|(?:[a-z][a-z0-9+.-]*:)?//[^/\s]+@[^\s]*`)

func (n *network) githubText(s string) string {
	const mask = "[已隐藏]"
	if n.cfg.Token != "" {
		s = strings.ReplaceAll(s, n.cfg.Token, mask)
	}
	if n.cfg.Password != "" {
		s = strings.ReplaceAll(s, n.cfg.Password, mask)
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	// Mask links before joining notices. A trailing URL would otherwise
	// swallow the fallback explanation and the next status in the log.
	s = privateURL.ReplaceAllString(s, "[URL]")
	s = githubCredential.ReplaceAllString(s, mask)
	s = strings.Join(strings.Fields(s), " ")
	// Redact before truncating, even when a credential crosses the cutoff.
	count := 0
	for i := range s {
		if count == 256 {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

// The caller has verified githubAPIChain and owns the response body.
func (n *network) githubDetail(r *http.Response) (message, detail string) {
	mode := "匿名"
	if r.Request.Header.Get("Authorization") != "" {
		mode = "令牌"
	}
	// A repository redirect can replace owner/name with a numeric ID.
	req := r.Request
	for req.Response != nil {
		req = req.Response.Request
	}
	parts := []string{mode}
	if path := req.URL.EscapedPath(); path == "/user" {
		parts = append(parts, path)
	} else if name := githubRepo(path); name != "" && len(name) <= 140 {
		parts = append(parts, n.githubText(name))
	}
	remaining := quotaNumber(r.Header, "X-RateLimit-Remaining")
	limit := quotaNumber(r.Header, "X-RateLimit-Limit")
	switch {
	case remaining >= 0 && limit > 0 && remaining <= limit:
		parts = append(parts, fmt.Sprintf("剩余 %d/%d", remaining, limit))
	case remaining >= 0 && limit < 0:
		parts = append(parts, fmt.Sprintf("剩余 %d", remaining))
	case limit > 0 && remaining < 0:
		parts = append(parts, fmt.Sprintf("上限 %d", limit))
	}
	reset := time.Unix(quotaNumber(r.Header, "X-RateLimit-Reset"), 0)
	if (apiUsage{reset: reset}).current() {
		parts = append(parts, reset.Local().Format("15:04:05 重置"))
	}
	if wait := quotaNumber(r.Header, "Retry-After"); wait >= 0 && wait < 86400 {
		parts = append(parts, fmt.Sprintf("%d 秒后重试", wait))
	} else if values := r.Header.Values("Retry-After"); len(values) == 1 {
		if at, e := http.ParseTime(values[0]); e == nil && (apiUsage{reset: at}).current() {
			parts = append(parts, at.Local().Format("15:04:05 后重试"))
		}
	}
	var body struct {
		Message string `json:"message"`
	}
	if b, e := readLimit(r.Body, 16<<10); e == nil && json.Unmarshal(b, &body) == nil {
		message = n.githubText(body.Message)
	}
	return message, strings.Join(parts, "，")
}
