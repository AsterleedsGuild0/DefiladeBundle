package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoaderOfficialFallback(t *testing.T) {
	base, err := parseLoader(resources.Baseline)
	must(t, err)
	next := base
	next.Revision++
	raw, err := json.Marshal(next)
	must(t, err)
	api, err := json.Marshal(map[string]any{"encoding": "base64", "content": raw})
	must(t, err)
	for _, tc := range []struct {
		name        string
		rawStatus   int
		apiStatus   int
		apiBody     string
		want        int
		wantMessage string
	}{
		{"Raw works without API", 200, 0, "", next.Revision, ""},
		{"Raw unavailable", 502, 200, string(api), next.Revision, ""},
		{"offline", 502, 503, "", base.Revision, "使用内置 DFL 清单"},
		{"malformed file", 502, 200, `{"encoding":"base64","content":"!"}`, 0, "清单格式错误"},
		{"invalid manifest", 502, 200, `{"encoding":"base64","content":"e30="}`, 0, "不兼容的 DFL 清单"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
				switch r.URL.String() {
				case "https://raw.githubusercontent.com/AsterleedsGuild0/DefiladeModManager/main/internal/catalog/dfl.json":
					return tc.rawStatus, nil, string(raw)
				case "https://api.github.com/repos/AsterleedsGuild0/DefiladeModManager/contents/internal/catalog/dfl.json?ref=main":
					if tc.apiStatus == 0 {
						t.Fatal("spent API quota despite successful Raw response")
					}
					return tc.apiStatus, nil, tc.apiBody
				default:
					t.Fatalf("unexpected manifest request: %s", r.URL)
					return 404, nil, ""
				}
			})
			d, err := n.loader(t.Context())
			if d.Revision != tc.want || (err == nil) != (tc.wantMessage == "") || err != nil && !strings.Contains(err.Error(), tc.wantMessage) {
				t.Fatalf("revision %d, error %v", d.Revision, err)
			}
		})
	}
}

func TestMixedCatalog(t *testing.T) {
	cfg := defaultSettings()
	n, e := connect(cfg, func(string, float64) {})
	must(t, e)
	defer n.client.CloseIdleConnections()
	for in, want := range map[string]string{"owner/repo": "https://raw.githubusercontent.com/owner/repo/main/mods.json", "https://github.com/owner/repo/": "https://raw.githubusercontent.com/owner/repo/main/mods.json", "https://github.com/owner/repo/blob/dev/list/mods.json": "https://raw.githubusercontent.com/owner/repo/dev/list/mods.json"} {
		got, err := sourceAddress(in)
		must(t, err)
		if got != want {
			t.Fatal(got)
		}
	}
	dir := t.TempDir()
	writeFile(t, dir, "index.json", sourceTemplate)
	s, e := n.source(t.Context(), filepath.Join(dir, "index.json"))
	must(t, e)
	if !strings.Contains(s.summary(), "DFL 1  ·  SE 1") {
		t.Fatal(s.summary())
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"schemaVersion":1,"name":"Both","mods":[{"id":"both","name":"Alpha","framework":"DFL","repo":"user/alpha","archive":"alpha-{tag}.zip"},{"id":"both","name":"Beta","framework":"SE","description":"Mode","author":"Creator","url":"packages/beta.zip","version":"v1.2.0","size":3,"sha256":%q}]}`, storage.Digest([]byte("zip")))
	}))
	defer server.Close()
	n.client = server.Client()
	s, e = n.source(t.Context(), server.URL+"/dev/mods.json")
	must(t, e)
	if s.Mods[0].ID != "both" || s.Mods[1].ID != "se:both" || s.Mods[1].URL != server.URL+"/dev/packages/beta.zip" || s.Mods[1].Author != "Creator" {
		t.Fatal(s)
	}
	for _, u := range []string{"../bad.zip", "http://unsafe.example/bad.zip", "%2e%2e/x.zip", "pack.zip"} {
		writeFile(t, dir, "index.json", fmt.Sprintf(`{"schemaVersion":1,"name":"Test","baseURL":"https://example.com/files/","mods":[{"id":"test","name":"Demo","framework":"SE","url":%q,"version":"v1.0.0","size":3,"sha256":%q}]}`, u, storage.Digest([]byte("zip"))))
		s, e = n.source(t.Context(), filepath.Join(dir, "index.json"))
		if u == "pack.zip" {
			must(t, e)
			if s.Mods[0].URL != "https://example.com/files/pack.zip" {
				t.Fatal(s)
			}
		} else if e == nil {
			t.Fatal(u)
		}
	}
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click(widgets.Pages[3]))
	if !tt.HasText("内置数据源") || !tt.HasText("复制聚合源模板") {
		t.Fatal("source controls missing")
	}
}
func TestRequestTimeout(t *testing.T) {
	for _, value := range []int{-1, 0, 1, 30, 600, 601} {
		cfg := defaultSettings()
		cfg.TimeoutSeconds = value
		normalize(&cfg)
		client, e := transport.HTTPClient(cfg)
		must(t, e)
		want := value
		if value < 1 || value > 600 {
			want = 10
		}
		if client.Timeout != time.Duration(want)*time.Second {
			t.Fatal(value, client.Timeout)
		}
	}
	cfg := defaultSettings()
	a := newDesktop(cfg)
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click(widgets.Pages[4]))
	if !tt.HasText("请求超时（秒）") || !tt.HasText("10") {
		t.Fatal("timeout setting missing")
	}
	cfg.TimeoutSeconds = 1
	n, e := connect(cfg, func(string, float64) {})
	must(t, e)
	defer n.client.CloseIdleConnections()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	n.client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, e = n.metadata(ctx, server.URL)
	if !errors.Is(e, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatal(e)
	}
}
