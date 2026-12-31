package app

import (
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeServer func(*http.Request) (int, http.Header, string)

func (f fakeServer) RoundTrip(r *http.Request) (*http.Response, error) {
	status, h, body := f(r)
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}
func fakeNetwork(t *testing.T, token string, f fakeServer) *network {
	t.Helper()
	before := platform.DataDir
	platform.DataDir = t.TempDir()
	t.Cleanup(func() { platform.DataDir = before })
	cfg := defaultSettings()
	cfg.Token = token
	n, e := connect(cfg, func(string, float64) {})
	must(t, e)
	n.client.Transport = f
	return n
}
func releaseList(repo, tag string, prerelease bool, digest string) string {
	name := "Demo-" + tag + ".zip"
	return fmt.Sprintf(`[{"tag_name":%q,"prerelease":%t,"assets":[{"name":%q,"size":3,"digest":%q,"browser_download_url":"https://github.com/%s/releases/download/%s/%s"},{"name":"SHA256SUMS.txt","browser_download_url":"https://github.com/%s/releases/download/%s/SHA256SUMS.txt"}]}]`, tag, prerelease, name, digest, repo, tag, name, repo, tag)
}
func demo(repo string) mod {
	return mod{Repo: repo, Archive: "Demo-{tag}.zip", Provider: "github", AllowPrerelease: true}
}

func TestGitHubToken(t *testing.T) {
	hash := storage.Digest([]byte("zip"))
	var seen []string
	serve := fakeServer(func(r *http.Request) (int, http.Header, string) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, r.URL.Host+" "+auth)
		switch {
		case r.URL.Host != "api.github.com":
			if strings.HasSuffix(r.URL.Path, "/SHA256SUMS.txt") {
				return 200, nil, hash + "  Demo-v1.0.0.zip\n"
			}
			return 200, nil, releaseList("o/moved", "v1.0.0", false, "sha256:"+hash)
		case auth == "Bearer github_pat_expired":
			return 401, nil, ""
		case auth == "Bearer github_pat_blocked":
			return 403, http.Header{"X-Ratelimit-Remaining": {"4999"}}, ""
		case strings.Contains(r.URL.Path, "/moved/"):
			return 301, http.Header{"Location": {"https://elsewhere.example/releases"}}, ""
		}
		return 200, nil, releaseList("o/r", "v1.0.0", false, "")
	})
	n := fakeNetwork(t, "github_pat_good", serve)
	for _, repo := range []string{"o/r", "o/moved"} {
		c, e := n.latest(t.Context(), demo(repo))
		must(t, e)
		if c.Version != "v1.0.0" || c.Hash != hash {
			t.Fatal(c)
		}
	}
	if !slices.Equal(seen, []string{"api.github.com Bearer github_pat_good", "github.com ", "api.github.com Bearer github_pat_good", "elsewhere.example "}) || len(n.notices()) != 0 {
		t.Fatal(seen, n.notices())
	}
	for token, reason := range map[string]string{"github_pat_expired": "HTTP 401", "github_pat_blocked": "HTTP 403"} {
		seen = nil
		n = fakeNetwork(t, token, serve)
		for range 2 {
			_, e := n.latest(t.Context(), demo("o/r"))
			must(t, e)
		}
		notice := strings.Join(n.notices(), "")
		if !slices.Equal(seen, []string{"api.github.com Bearer " + token, "api.github.com ", "github.com ", "api.github.com ", "github.com "}) || !strings.Contains(notice, reason) || !strings.Contains(notice, "匿名") || strings.Contains(notice, token) {
			t.Fatal(seen, notice)
		}
		if reason == "HTTP 403" && (!strings.Contains(notice, "访问受限") || strings.Contains(notice, "过期")) {
			t.Fatal(notice)
		}
	}
}

func TestGitHubQuota(t *testing.T) {
	hash := storage.Digest([]byte("zip"))
	reset := time.Now().Add(20 * time.Minute)
	calls := 0
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		switch {
		case r.URL.Host == "api.github.com":
			calls++
			return 403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {strconv.FormatInt(reset.Unix(), 10)}}, ""
		case strings.HasPrefix(r.URL.Path, "/o/sums/"):
			return 200, nil, "bad  Demo-v9.0.0.zip\n" + hash + "  Other-v8.0.0.zip\n" + hash + " *Demo-v1.3.0.zip\n"
		}
		return 404, nil, ""
	})
	store := func(repo, tag string, prerelease bool) {
		must(t, storage.SaveJSON(cacheFile(releasesURL(repo, 1)), cached{`"etag"`, json.RawMessage(releaseList(repo, tag, prerelease, "sha256:"+hash)), time.Now()}))
	}
	c, e := n.latest(t.Context(), demo("o/sums"))
	must(t, e)
	if c != (candidate{Version: "v1.3.0", Name: "Demo-v1.3.0.zip", URL: "https://github.com/o/sums/releases/download/v1.3.0/Demo-v1.3.0.zip", Hash: hash}) {
		t.Fatal(c)
	}
	var quota *quotaError
	if _, e = n.latest(t.Context(), demo("o/none")); !errors.As(e, &quota) || !strings.Contains(e.Error(), reset.Format("15:04")) {
		t.Fatal(e)
	}
	// The stored list also knows prereleases, whichever source is newer wins.
	store("o/none", "v0.2.0", true)
	for repo, want := range map[string]string{"o/none": "v0.2.0", "o/sums": "v1.3.0"} {
		if repo == "o/sums" {
			store(repo, "v1.2.0", false)
		}
		if c, e = n.latest(t.Context(), demo(repo)); e != nil || c.Version != want {
			t.Fatal(c, e)
		}
	}
	store("o/sums", "v1.4.0-rc.1", true)
	if c, e = n.latest(t.Context(), demo("o/sums")); e != nil || c.Version != "v1.4.0-rc.1" {
		t.Fatal(c, e)
	}
	if calls != 1 || len(n.notices()) != 1 || !strings.Contains(n.notices()[0], "仅部分项目") {
		t.Fatal(calls, n.notices())
	}
	if res := n.measure(t.Context(), transport.Only); res["api"].Err == "" {
		t.Fatal("API reported reachable without quota")
	}
}

func TestSecondaryLimit(t *testing.T) {
	for _, tc := range []struct {
		status int
		header http.Header
		reason string
	}{
		{429, http.Header{"Retry-After": {"60"}}, "次级限流"},
		{429, nil, "次级限流"},
		{403, http.Header{"Retry-After": {"60"}}, "次级限流"},
		{403, http.Header{"X-Ratelimit-Remaining": {"0"}}, "限额已用完"},
		{429, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"invalid"}}, "限额已用完"},
	} {
		calls := 0
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			if r.URL.Host != "api.github.com" {
				return 404, nil, ""
			}
			calls++
			return tc.status, tc.header, "private-value"
		})
		_, e := n.latest(t.Context(), demo("o/r"))
		notice := strings.Join(n.notices(), "")
		var q *quotaError
		if calls != 1 || !errors.As(e, &q) || strings.Contains(notice, "匿名") || strings.Contains(notice, "private-value") ||
			!strings.Contains(notice, fmt.Sprintf("HTTP %d", tc.status)) || !strings.Contains(notice, tc.reason) || probeReason(probeError(e)) != q.summary() {
			t.Fatal(tc, calls, e, notice)
		}
		if tc.header.Get("Retry-After") == "60" && (q.Reset.IsZero() || time.Until(q.Reset) > time.Minute) {
			t.Fatal(q)
		}
	}
}

func TestGitHubMessageLimitWithoutHeaders(t *testing.T) {
	for _, tc := range []struct {
		message   string
		secondary bool
	}{
		{"You have exceeded a secondary rate limit. Please wait a few minutes before you try again.", true},
		{"API rate limit exceeded for this user.", false},
	} {
		calls := 0
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			calls++
			return 403, nil, `{"message":"` + tc.message + `"}`
		})
		_, e := n.metadata(t.Context(), releasesURL("org/limited", 1))
		var limit *quotaError
		if !errors.As(e, &limit) || limit.secondary != tc.secondary || calls != 1 {
			t.Fatalf("limit retried anonymously or misclassified: calls=%d error=%v", calls, e)
		}
		notice := strings.Join(n.notices(), "")
		if !strings.Contains(notice, tc.message) || !strings.Contains(notice, "org/limited") || strings.Contains(probeError(e), tc.message) {
			t.Fatalf("unexpected diagnostic: %s / %s", notice, probeError(e))
		}
	}
}

func TestUnsupportedToken(t *testing.T) {
	for _, token := range []string{"ghp_private", "unknown-private", "github_pat_malformed!", ""} {
		calls := 0
		n := fakeNetwork(t, token, func(r *http.Request) (int, http.Header, string) {
			calls++
			if r.Header.Get("Authorization") != "" {
				t.Fatal("unsupported credential sent")
			}
			return 200, nil, "[]"
		})
		e := n.verifyToken(t.Context())
		if e == nil || calls != 0 {
			t.Fatal(e, calls)
		}
		_, err := n.metadata(t.Context(), releasesURL("o/r", 1))
		must(t, err)
		notice := strings.Join(n.notices(), "")
		if calls != 1 || (token == "") != (notice == "") {
			t.Fatal(calls, notice)
		}
		if token != "" && (!strings.Contains(notice, "匿名") || !strings.Contains(notice, "网络设置") || strings.Contains(notice+probeError(e), token)) {
			t.Fatal(notice, e)
		}
	}
}

func TestGitHubRedirectBoundary(t *testing.T) {
	for _, host := range []string{"other.api.github.com", "api.github.com:8443", "mirror.example"} {
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			if r.URL.Host == "api.github.com" {
				return 302, http.Header{"Location": {"https://" + host + "/data"}}, ""
			}
			if r.Header.Get("Authorization") != "" {
				t.Fatal("redirect forwarded token to", host)
			}
			return 403, http.Header{"X-Ratelimit-Remaining": {"0"}}, ""
		})
		_, e := n.metadata(t.Context(), releasesURL("o/r", 1))
		if e == nil || !strings.Contains(e.Error(), "HTTP 403") || len(n.notices()) != 0 {
			t.Fatal(host, e, n.notices())
		}
	}
}

func TestTokenFallbackFailure(t *testing.T) {
	calls := 0
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		calls++
		if r.Header.Get("Authorization") != "" {
			return 401, nil, "private-value"
		}
		return 429, http.Header{"Retry-After": {"https://example.invalid/private-value"}}, "private-value"
	})
	_, e := n.metadata(t.Context(), releasesURL("o/r", 1))
	var q *quotaError
	if calls != 2 || !errors.As(e, &q) {
		t.Fatal(calls, e)
	}
	for _, msg := range []string{e.Error(), strings.Join(n.notices(), "")} {
		if !strings.Contains(msg, "HTTP 401") || !strings.Contains(msg, "HTTP 429") || strings.Contains(msg, "private-value") {
			t.Fatal(msg)
		}
	}
}

func TestVerifyToken(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	calls := 0
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		calls++
		if r.Method != http.MethodGet || r.URL.String() != "https://api.github.com/user" || r.Header.Get("Authorization") != "Bearer github_pat_good" || r.Header.Get("If-None-Match") != "" {
			t.Fatal("incorrect verification request")
		}
		h := quotaHeaders("4999", "5000", reset)
		h.Set("ETag", `"private-value"`)
		return 200, h, `{"login":"private-value"}`
	})
	for range 2 {
		must(t, n.verifyToken(t.Context()))
	}
	if calls != 2 || !strings.Contains(n.quotaText(), "4999/5000") {
		t.Fatal(calls, n.quotaText())
	}
	if _, e := os.Stat(cacheFile(githubAPI + "user")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("profile cached", e)
	}
}

func TestVerifyTokenRejectsForeignResponse(t *testing.T) {
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		r.URL.Host = "mirror.example"
		return 200, quotaHeaders("4999", "5000", time.Now().Add(time.Hour)), "{}"
	})
	if e := n.verifyToken(t.Context()); e == nil || n.quotaText() != "" {
		t.Fatal("unexpected origin verified", e, n.quotaText())
	}
}

func TestVerifyTokenRefused(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{
		{401, "认证失败"}, {403, "访问受限"}, {429, "次级限流"},
		{301, "HTTP 301"}, {302, "HTTP 302"}, {304, "HTTP 304"}, {206, "HTTP 206"}, {503, "HTTP 503"},
	} {
		calls := 0
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			calls++
			if calls > 1 || r.Header.Get("Authorization") == "" {
				return 200, nil, "{}"
			}
			h := http.Header{"Location": {githubAPI + "private-value"}, "X-Private": {"private-value"}}
			if tc.status == 503 {
				h.Set("Retry-After", "https://example.invalid/private-value")
			}
			return tc.status, h, `{"message":"GitHub refused this request","other":"private-value"}`
		})
		e := n.verifyToken(t.Context())
		if e == nil || calls != 1 || len(n.notices()) != 0 {
			t.Fatal(tc, e, calls, n.notices())
		}
		if !strings.Contains(e.Error(), "GitHub refused this request") || !strings.Contains(e.Error(), "/user") || strings.Contains(probeError(e), "GitHub refused this request") {
			t.Fatalf("missing live or unexpected persisted diagnostic: %v / %s", e, probeError(e))
		}
		for _, msg := range []string{e.Error(), probeError(e)} {
			if !strings.Contains(msg, fmt.Sprintf("HTTP %d", tc.status)) || !strings.Contains(msg, tc.reason) ||
				strings.Contains(msg, "github_pat_good") || strings.Contains(msg, "private-value") || strings.Contains(msg, "https://") {
				t.Fatal(tc, msg)
			}
		}
	}
}
