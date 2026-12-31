package app

import (
	"context"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNetworkFormConnectionDraft(t *testing.T) {
	saved := transport.Settings{Mode: transport.Direct, Token: "github_pat_saved", TimeoutSeconds: 60}
	f := networkForm{mode: transport.Custom, proxy: " socks5h://localhost:1080 ", user: "proxy", password: " secret ", timeout: " 7 ", strategy: transport.First, token: "ghp_legacy"}
	c, err := f.settings(saved, true)
	must(t, err)
	if c.Token != f.token || c.Mode != transport.Custom || c.Proxy != "socks5h://localhost:1080" || c.User != f.user || c.Password != f.password || c.Strategy != f.strategy || c.Timeout() != 7*time.Second {
		t.Fatal("connection test must use draft values even when the token is unsupported")
	}
	if _, err := f.settings(saved, false); err == nil {
		t.Fatal("saving must reject a classic token")
	}
	for _, testingConnection := range []bool{true, false} {
		for _, token := range []string{"  ", " github_pat_new "} {
			f.token = token
			c, err := f.settings(saved, testingConnection)
			must(t, err)
			if c.Token != strings.TrimSpace(token) {
				t.Fatal("cleared or replaced token fell back to the saved value")
			}
		}
	}
	f.timeout = "601"
	for _, testingConnection := range []bool{true, false} {
		if _, err := f.settings(saved, testingConnection); err == nil {
			t.Fatal("invalid draft timeout silently fell back to the saved timeout")
		}
	}
}

func TestAnonymousConnectionAPIResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		header http.Header
		want   string
	}{
		{"authentication", 401, nil, "要求认证"},
		{"denied", 403, nil, "匿名访问受限"},
		{"exhausted", 403, http.Header{"X-Ratelimit-Remaining": {"0"}}, "限额已用完"},
		{"throttled", 429, nil, "限流"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
				if r.URL.String() != githubAPI || r.Header.Get("Authorization") != "" {
					t.Fatal("connection test must only call the API root anonymously")
				}
				return tc.status, tc.header, ""
			})
			r := n.checkConnection(t.Context())
			if r.anonymousOK || r.token != "" || !strings.Contains(r.anonymous, "可达") || !strings.Contains(r.anonymous, tc.want) {
				t.Fatalf("API refusal mistaken for a connectivity failure or wrong reason: %+v", r)
			}
		})
	}
}

func TestAnonymousConnectionRejectsPortal(t *testing.T) {
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host != "api.github.com" {
			t.Fatal("followed a redirect away from the API")
		}
		return 302, http.Header{"Location": {"https://portal.example.org/"}}, ""
	})
	r := n.checkConnection(t.Context())
	if level, _ := r.summary(); r.anonymousOK || level != "失败" || !strings.Contains(r.anonymous, "HTTP 302") {
		t.Fatal("redirect should not count as a successful API connection", r)
	}
}

func TestConnectionWithoutUsableToken(t *testing.T) {
	for _, tc := range []struct{ token, issue string }{
		{"", ""},
		{"ghp_private", "旧版令牌"},
		{"github_pat_private!", "格式不正确"},
	} {
		var calls atomic.Int32
		n := fakeNetwork(t, tc.token, func(r *http.Request) (int, http.Header, string) {
			calls.Add(1)
			if r.URL.String() != githubAPI || r.Header.Get("Authorization") != "" {
				t.Error("unsupported or empty credential used for verification")
			}
			return 200, quotaHeaders("59", "60", time.Now().Add(time.Hour)), ""
		})
		r := n.checkConnection(t.Context())
		level, msg := r.summary()
		if calls.Load() != 1 || !r.anonymousOK || r.tokenOK || !strings.Contains(r.anonymous, "59/60") {
			t.Fatal(calls.Load(), r)
		}
		if tc.token == "" {
			if level != "成功" || r.token != "" || strings.Contains(msg, "令牌") {
				t.Fatal(r, level, msg)
			}
		} else if level != "提示" || !strings.Contains(r.token, tc.issue) || !strings.Contains(r.token, "未发送") || strings.Contains(r.token+msg, "private") {
			t.Fatal(r, level, msg)
		}
	}
}

func TestConnectionIndependentQuotas(t *testing.T) {
	anonymousReset := time.Now().Add(15 * time.Minute)
	tokenReset := anonymousReset.Add(30 * time.Minute)
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		auth := r.Header.Get("Authorization")
		switch {
		case r.URL.String() == githubAPI && auth == "":
			return 403, quotaHeaders("0", "60", anonymousReset), `{"message":"API rate limit exceeded for private-value"}`
		case r.URL.String() == githubAPI+"user" && auth == "Bearer github_pat_good":
			return 200, quotaHeaders("4967", "5000", tokenReset), `{"login":"private-value"}`
		default:
			t.Error("unexpected endpoint or credential")
			return 500, nil, ""
		}
	})
	r := n.checkConnection(t.Context())
	level, msg := r.summary()
	if r.anonymousOK || !r.tokenOK || level != "提示" || !strings.Contains(msg, "匿名访问受限") || !strings.Contains(msg, "令牌有效") {
		t.Fatal(r, level, msg)
	}
	for _, want := range []string{"匿名", "可达", "HTTP 403", "限额已用完", "0/60", anonymousReset.Format("15:04:05")} {
		if strings.Count(r.anonymous, want) != 1 || strings.Contains(r.token, want) {
			t.Fatal(want, r)
		}
	}
	for _, want := range []string{"令牌有效", "4967/5000", tokenReset.Format("15:04:05")} {
		if strings.Count(r.token, want) != 1 || strings.Contains(r.anonymous, want) {
			t.Fatal(want, r)
		}
	}
	if strings.Contains(msg, "剩余") || strings.ContainsAny(r.anonymous+r.token+msg, "\r\n") || strings.Contains(r.anonymous+r.token+msg, "private-value") {
		t.Fatal(r, msg)
	}
}

func TestConnectionIndependentOutcomes(t *testing.T) {
	for _, tc := range []struct {
		anonymous, token int
		level, reason    string
	}{
		{200, 200, "成功", "令牌有效"},
		{503, 200, "提示", "令牌有效"},
		{200, 401, "提示", "认证失败"},
		{200, 403, "提示", "访问受限"},
		{200, 429, "提示", "次级限流"},
		{200, 302, "提示", "HTTP 302"},
		{503, 401, "失败", "认证失败"},
	} {
		var calls atomic.Int32
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			calls.Add(1)
			if r.URL.String() == githubAPI && r.Header.Get("Authorization") == "" {
				return tc.anonymous, nil, ""
			}
			if r.URL.String() != githubAPI+"user" || r.Header.Get("Authorization") != "Bearer github_pat_good" {
				t.Error("followed a redirect or retried without the token")
			}
			h := http.Header{"Location": {"https://portal.example.org/"}, "Retry-After": {"60"}}
			if tc.token != 429 {
				h.Del("Retry-After")
			}
			return tc.token, h, `{"message":"private-value github_pat_good"}`
		})
		r := n.checkConnection(t.Context())
		level, msg := r.summary()
		if calls.Load() != 2 || r.anonymousOK != (tc.anonymous == 200) || r.tokenOK != (tc.token == 200) || !strings.Contains(r.token, tc.reason) || level != tc.level {
			t.Fatal(tc, calls.Load(), r, level, msg)
		}
		if tc.token == 429 && !strings.Contains(r.token, "后重试") {
			t.Fatal("missing recovery time", r)
		}
		if !strings.Contains(msg, "匿名") || !strings.Contains(msg, "令牌") || strings.Contains(msg+r.token, "private-value") || strings.Contains(msg+r.token, "github_pat_good") {
			t.Fatal(tc, r, msg)
		}
	}
}

func TestConnectionCancelsBothRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var started atomic.Int32
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if started.Add(1) == 2 {
			cancel()
		}
		<-r.Context().Done()
		return 503, nil, ""
	})
	n.checkConnection(ctx)
	if ctx.Err() != context.Canceled || started.Load() != 2 {
		t.Fatal("requests did not run concurrently under the same cancellation", ctx.Err(), started.Load())
	}
}

func TestSteamProxyAdviceByResolver(t *testing.T) {
	if steamProxyHint(transport.Direct, "socks5://localhost:1080") != "" {
		t.Fatal("direct mode must ignore the hidden custom proxy")
	}
	if !strings.Contains(steamProxyHint(transport.System, "socks5://localhost:1080"), "系统代理") {
		t.Fatal("system mode must explain bypass rules, not the hidden proxy scheme")
	}
	if !strings.Contains(steamProxyHint(transport.Custom, " SOCKS5://localhost:1080 "), "本机解析") {
		t.Fatal("SOCKS5 uses local resolution")
	}
	for _, scheme := range []string{"socks5h", "http", "https"} {
		if !strings.Contains(steamProxyHint(transport.Custom, scheme+"://localhost:1080"), "代理解析") {
			t.Fatalf("%s forwards the target domain to the proxy", scheme)
		}
	}
}
