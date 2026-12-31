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
	if a.busy.Peek() || !tt.HasText("one.invalid") || !tt.HasText("two.invalid") || !tt.HasText("可能暴露出口 IP") {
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
	must(t, tt.Click(transport.OfficialProxy+" 测速"))
	check("api.github.com:443", "raw.githubusercontent.com:443")
	must(t, tt.Click("保存设置"))
	check()
	if a.cfg.TimeoutSeconds == cfg.TimeoutSeconds || a.cfg.Strategy != transport.Only || len(a.cfg.Timings) != 0 {
		t.Fatal("probes discarded draft edits or saving started another measurement")
	}
}

func TestProbeOfficialRowActions(t *testing.T) {
	c := defaultSettings()
	c.Mode, c.Proxy = transport.Custom, "http://proxy.invalid:8080"
	c.Mirrors = nil
	a := newDesktop(c)
	var calls []string
	tt := ui.NewTester(func() {
		a.probeControls(ui.NewSignal(c.Strategy), func(route string) { calls = append(calls, route) })
	}, 1120, 1000)
	defer tt.Close()
	must(t, tt.Click(transport.OfficialDirect+" 测速"))
	must(t, tt.Click(transport.OfficialProxy+" 测速"))
	must(t, tt.Click("全部线路测速"))
	if !slices.Equal(calls, []string{transport.OfficialDirect, transport.Only}) || !tt.HasText("可能暴露出口 IP") || tt.HasText("第三方镜像：") {
		t.Fatalf("single and batch actions not isolated: %q", calls)
	}
	must(t, tt.Click("继续测速"))
	if !slices.Equal(calls, []string{transport.OfficialDirect, transport.Only, ""}) {
		t.Fatalf("batch not dispatched once: %q", calls)
	}
}

func TestProbeOfficialRowsAndDetails(t *testing.T) {
	before := platform.DataDir
	platform.DataDir = t.TempDir()
	defer func() { platform.DataDir = before }()
	c := defaultSettings()
	c.Mode, c.Proxy = transport.Custom, "socks5://127.0.0.1:7890"
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	sample := transport.Measurement{At: at, MS: 825, Bytes: 8192, Phases: transport.Phases{
		ConnNS: int64(400 * time.Millisecond), TLSUnmeasured: true, FirstByteNS: int64(750 * time.Millisecond),
		Redirects: 1, NewConns: 2, Protocol: "HTTP/2.0", BodyNS: int64(50 * time.Millisecond), BodyBytes: 4096,
	}}
	c.Comparison = &transport.RouteComparison{Configured: sample, Direct: transport.Measurement{At: at, Err: "HTTP 503"}}
	c.Downloads = map[string]transport.Measurement{transport.Only: {At: at, MS: 2000, Bytes: 8 << 20, Phases: transport.Phases{BodyNS: int64(time.Second), BodyBytes: 7 << 20}}}
	c.Timings = map[string]transport.Measurement{"Mirror/release": {MS: 215, Bytes: 2048, ElapsedNS: 215000000}}
	normalize(&c)
	c.Mirrors = []transport.Endpoint{{Name: "Mirror", Address: "https://example.invalid/", Release: true}}
	a := newDesktop(c)
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 1500)
	defer tt.Close()
	for _, label := range []string{transport.OfficialDirect, transport.OfficialProxy, "825 ms", "GitHub 官方（直连） · 附件：HTTP 503", "样本不足", "80.0 KiB/s"} {
		if !tt.HasText(label) {
			t.Fatalf("missing comparison or legacy state: %s", label)
		}
	}
	must(t, tt.Click(transport.OfficialDirect+" 详情"))
	if !tt.HasText("不使用管理器代理") || tt.HasText("最近一次实际下载") {
		t.Fatal("direct path displayed proxy download details")
	}
	must(t, tt.Click("收起"))
	must(t, tt.Click(transport.OfficialProxy+" 详情"))
	for _, label := range []string{"HTTP/2.0", "TLS 未单列", "新建连接 2 次", "重定向 1 次", "首块后 4096 字节", "最近一次实际下载", "7.00 MiB/s"} {
		if !tt.HasText(label) {
			t.Fatalf("missing detail: %s", label)
		}
	}
	must(t, tt.Click("收起"))
	must(t, tt.Click("Mirror 详情"))
	if !tt.HasText("第三方下载镜像 · example.invalid") || !tt.HasText("旧记录没有分段计时") || tt.HasText("最近一次实际下载") {
		t.Fatal("wrong mirror or unrelated transfer displayed")
	}
	must(t, tt.Click("请求超时输入框"))
	tt.Type("2")
	must(t, tt.Click("保存设置"))
	if len(a.cfg.Timings) != 0 || a.cfg.Downloads != nil || tt.HasText("HTTP 503") {
		t.Fatal("network settings change retained stale comparison or download")
	}
}

func TestProbeDirectOnly(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 900)
	defer tt.Close()
	if !tt.HasExactText(transport.OfficialDirect) || tt.HasExactText(transport.OfficialProxy) {
		t.Fatal("direct mode must not offer a proxy route")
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
	n.cfg.Downloads = map[string]transport.Measurement{"A": {MS: 100}, "B": {MS: 200}}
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
	if len(c.Downloads) != 1 || c.Downloads["B"].MS != 200 {
		t.Fatal("refreshed address reused old download results")
	}
}
