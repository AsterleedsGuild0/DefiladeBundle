package app

import (
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestProbeButtonsAndConsent(t *testing.T) {
	before := platform.DataDir
	platform.DataDir = t.TempDir()
	defer func() { platform.DataDir = before }()
	var mu sync.Mutex
	var requests []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	cfg := defaultSettings()
	cfg.Mode, cfg.Proxy = transport.Custom, proxy.URL
	cfg.Mirrors = []transport.Endpoint{{Name: "A", Address: "https://one.invalid/", Raw: true}, {Name: "B", Address: "https://two.invalid/", Raw: true}}
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 1120, 1300)
	defer tt.Close()
	check := func(want ...string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for a.busy.Peek() && time.Now().Before(deadline) {
			runtime.Gosched()
			tt.Frame()
		}
		mu.Lock()
		defer mu.Unlock()
		if a.busy.Peek() || !slices.Equal(requests, want) {
			t.Fatalf("requests %v, want %v; %s", requests, want, a.status.Peek())
		}
		requests = nil
	}
	must(t, tt.Click("请求超时输入框"))
	tt.Type("2")
	must(t, tt.Click("全部线路测速"))
	if a.busy.Peek() || !tt.HasText("one.invalid") || !tt.HasText("two.invalid") {
		t.Fatal("all-route confirmation must precede network access")
	}
	must(t, tt.Click("取消"))
	check()
	if _, err := os.Stat(configFile()); !os.IsNotExist(err) {
		t.Fatal("cancelled confirmation persisted settings")
	}
	must(t, tt.Click("B 测速"))
	if a.busy.Peek() || !tt.HasText("two.invalid") || tt.HasText("one.invalid") {
		t.Fatal("single-route confirmation included unrelated mirrors")
	}
	must(t, tt.Click("继续测速"))
	check("two.invalid:443")
	var saved transport.Settings
	must(t, storage.LoadJSON(configFile(), &saved))
	if saved.Strategy != transport.Only || saved.TimeoutSeconds != cfg.TimeoutSeconds || saved.Timings["B/raw"].Err == "" || len(saved.Timings) != 1 {
		t.Fatal("probe saved a draft or changed unrelated routes")
	}
	must(t, tt.Click("B 重新测速"))
	must(t, tt.Click("取消"))
	must(t, tt.Click(transport.Only+" 测速"))
	check("api.github.com:443", "raw.githubusercontent.com:443")
	must(t, tt.Click("全部线路测速"))
	must(t, tt.Click("继续测速"))
	check("api.github.com:443", "raw.githubusercontent.com:443", "one.invalid:443", "two.invalid:443")
	must(t, tt.Click("保存设置"))
	check()
	if a.cfg.TimeoutSeconds == cfg.TimeoutSeconds || a.cfg.Strategy != transport.Only || len(a.cfg.Timings) != 0 {
		t.Fatal("probes discarded draft edits or saving started another measurement")
	}
}

func TestProbeRefreshMirrorsOfficialOnly(t *testing.T) {
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host != "raw.githubusercontent.com" {
			t.Fatal("refresh contacted a mirror")
		}
		return 200, nil, `{"mirrors":[{"name":"A","prefix":"https://changed.invalid/","raw":true},{"name":"B","prefix":"https://two.invalid/","raw":true}]}`
	})
	n.cfg.Mirrors = []transport.Endpoint{{Name: "A", Address: "https://one.invalid/", Raw: true}, {Name: "B", Address: "https://two.invalid/", Raw: true}}
	n.cfg.Timings = map[string]transport.Measurement{"A/raw": {MS: 10}, "B/raw": {MS: 20}, "api": {MS: 30}}
	a := newDesktop(n.cfg)
	apply, _, err := a.refreshMirrors(t.Context(), n)
	must(t, err)
	apply()
	var c transport.Settings
	must(t, storage.LoadJSON(configFile(), &c))
	normalize(&c)
	if c.Strategy != transport.Only || len(c.Mirrors) != 2 || c.Mirrors[0].Address != "https://changed.invalid/" || len(c.Timings) != 2 || c.Timings["B/raw"].MS != 20 || c.Timings["api"].MS != 30 {
		t.Fatal("refreshed mirror list or per-address history not retained")
	}
}
