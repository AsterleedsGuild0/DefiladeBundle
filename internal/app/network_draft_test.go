package app

import (
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNetworkFormAnonymousDraft(t *testing.T) {
	saved := transport.Settings{Mode: transport.Direct, Token: "github_pat_saved", TimeoutSeconds: 60}
	f := networkForm{mode: transport.Custom, proxy: " socks5h://localhost:1080 ", user: "proxy", password: " secret ", timeout: " 7 ", strategy: transport.First, token: "ghp_legacy"}
	c, err := f.settings(saved, true)
	must(t, err)
	if c.Token != "" || c.Mode != transport.Custom || c.Proxy != "socks5h://localhost:1080" || c.User != f.user || c.Password != f.password || c.Strategy != f.strategy || c.Timeout() != 7*time.Second {
		t.Fatal("anonymous test must use the draft proxy and timeout without either token")
	}
	if _, err := f.settings(saved, false); err == nil {
		t.Fatal("save and verification must reject a classic token")
	}
	f.token = " github_pat_new "
	for _, anonymous := range []bool{true, false} {
		f.timeout = "601"
		if _, err := f.settings(saved, anonymous); err == nil {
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
			n := fakeNetwork(t, "github_pat_saved", func(r *http.Request) (int, http.Header, string) {
				if r.URL.String() != githubAPI || r.Header.Get("Authorization") != "" {
					t.Fatal("connection test must only call the API root anonymously")
				}
				return tc.status, tc.header, ""
			})
			_, msg, err := testConnection(t.Context(), n)
			if err != nil || !strings.Contains(msg, "可达") || !strings.Contains(msg, tc.want) {
				t.Fatalf("API refusal mistaken for a connectivity failure or wrong reason: %q, %v", msg, err)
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
	if _, _, err := testConnection(t.Context(), n); err == nil {
		t.Fatal("redirect should not count as a successful API connection")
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
