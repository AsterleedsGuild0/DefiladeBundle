package app

import (
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func githubDetailResponse(t *testing.T, path, body string) *http.Response {
	t.Helper()
	req, e := http.NewRequest(http.MethodGet, githubAPI+path, nil)
	if e != nil {
		t.Fatal(e)
	}
	return &http.Response{Request: req, StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestGitHubDetail(t *testing.T) {
	n := &network{cfg: transport.Settings{Token: "github_pat_private"}}
	r := githubDetailResponse(t, "repos/Org/Mod.main/releases?query=private", `{"message":"Resource not accessible by personal access token","documentation_url":"private"}`)
	r.Request.Header.Set("Authorization", "Bearer "+n.cfg.Token)
	r.Header.Set("X-RateLimit-Remaining", "0")
	r.Header.Set("X-RateLimit-Limit", "5000")
	at := time.Now().Add(time.Hour)
	r.Header.Set("X-RateLimit-Reset", strconv.FormatInt(at.Unix(), 10))
	r.Header.Set("Retry-After", "30")
	r.Header.Set("X-GitHub-SSO", "private")
	message, detail := n.githubDetail(r)
	if message != "Resource not accessible by personal access token" || detail != "令牌，Org/Mod.main，剩余 0/5000，"+at.Format("15:04:05")+" 重置，30 秒后重试" {
		t.Fatalf("message = %q, detail = %q", message, detail)
	}

	r = githubDetailResponse(t, "user?query=private", `{"message":"Bad credentials"}`)
	r.Header.Set("Retry-After", at.UTC().Format(http.TimeFormat))
	_, detail = n.githubDetail(r)
	if detail != "匿名，/user，"+at.Format("15:04:05")+" 后重试" {
		t.Fatalf("detail = %q", detail)
	}
}

func TestGitHubDetailRedaction(t *testing.T) {
	n := &network{cfg: transport.Settings{Token: "configured", Password: "password with spaces"}}
	r := githubDetailResponse(t, "repos/Org/configured/releases", `{"message":"Denied\r\nconfigured password with spaces BeArEr\tother-secret ghp_classic github_pat_fine socks5://user:p%40ss@proxy:42 https://host/?key=query-secret\u2028end"}`)
	message, detail := n.githubDetail(r)
	if !strings.HasPrefix(message, "Denied ") || !strings.HasSuffix(message, " end") {
		t.Fatalf("message = %q", message)
	}
	for _, secret := range []string{"configured", "password", "other-secret", "classic", "fine", "user", "p%40ss", "query-secret", "\r", "\n", "\t", "\u2028"} {
		if strings.Contains(message, secret) || strings.Contains(detail, secret) {
			t.Errorf("leaked %q", secret)
		}
	}
	r = githubDetailResponse(t, "user", `{"message":"`+strings.Repeat("错", 250)+`github_pat_sensitive `+strings.Repeat("x", 300)+`"}`)
	message, _ = n.githubDetail(r)
	if !utf8.ValidString(message) || strings.Contains(message, "github") || !strings.HasSuffix(message, "…") || utf8.RuneCountInString(message) > 257 {
		t.Fatalf("unsafe truncation: %q", message)
	}
}

func TestGitHubDetailInvalidInput(t *testing.T) {
	for _, body := range []string{"<html>private</html>", `{"error":"private"}`, `{"message":{"error":"private"}}`, `{"message":"private"} trailing`, `{"message":"private","padding":"` + strings.Repeat("x", 32<<10) + `"}`} {
		r := githubDetailResponse(t, "unexpected/private", body)
		r.Header.Add("X-RateLimit-Remaining", "0")
		r.Header.Add("X-RateLimit-Remaining", "1")
		r.Header.Set("X-RateLimit-Limit", "-1")
		r.Header.Set("X-RateLimit-Reset", "1")
		r.Header.Set("Retry-After", "999999999999999999999999")
		message, detail := new(network).githubDetail(r)
		if message != "" || detail != "匿名" {
			t.Fatalf("message = %q, detail = %q", message, detail)
		}
	}
}
