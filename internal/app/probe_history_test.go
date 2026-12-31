package app

import (
	"context"
	"encoding/json"
	"errors"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProbeLegacyHistory(t *testing.T) {
	cfg := defaultSettings()
	must(t, json.Unmarshal([]byte(`{"Timings":{"api":{"Err":"GitHub API 限额已用完，12:34 恢复"}}}`), &cfg))
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	a.probeQuota = "HTTP 429：GitHub API 触发次级限流，请在 12:34 后重试 · 匿名，12:34:50 重置，30 秒后重试\nGitHub API（令牌）剩余 4/5000，12:34 重置\nGitHub API（匿名）剩余 0/60，12:34 重置"
	tt := ui.NewTester(a.view, 940, 640)
	defer tt.Close()
	for _, text := range []string{"历史测速 · 时间未知", "不会随更新检查自动刷新", "测速时 · 官方 API：GitHub API 限额已用完", "测速时 · HTTP 429：GitHub API 触发次级限流", "测速时 · GitHub API（令牌）剩余 4/5000", "测速时 · GitHub API（匿名）剩余 0/60"} {
		if !tt.HasText(text) {
			t.Fatalf("missing historical context: %s", text)
		}
	}
	if tt.HasText("12:34") || tt.HasText("秒后重试") || tt.HasText("尚未测速") {
		t.Fatal("an old rate limit was presented as current advice or its measurement was lost")
	}
}

func TestProbeFailureOrderAndHistory(t *testing.T) {
	cfg := defaultSettings()
	cfg.Mirrors = []transport.Endpoint{{Name: "B", Raw: true}, {Name: "A", Release: true}}
	cfg.Timings = map[string]transport.Measurement{
		"api":                                   {Err: "HTTP 429：GitHub API 触发次级限流，请在 12:34 后重试"},
		transport.Only + "/release":             {Err: "官方 API 不可用"},
		transport.Only + "/raw":                 {Err: "代理 TLS 握手提前关闭（EOF），请检查节点和 DNS，混合端口可尝试 socks5:// 本机解析"},
		"B/raw":                                 {Err: "请求超时"},
		"A/release":                             {Err: "mirror.invalid HTTP 503，Retry-After: private-value"},
		"https://private-value@old.invalid/raw": {Err: "Get https://old.invalid/?token=private-value: EOF"},
		"private-value":                         {Err: "private-value HTTP 401"},
		"old/release":                           {MS: 23},
	}
	failures := probeFailures(cfg.Timings, cfg.Mirrors)
	want := []string{
		"官方 API：HTTP 429：GitHub API 触发次级限流",
		"GitHub 官方 · 附件：官方 API 不可用",
		"GitHub 官方 · Raw：代理 TLS 握手提前关闭（EOF），请检查节点和 DNS",
		"B · Raw：请求超时",
		"A · 附件：HTTP 503",
		"未列出的镜像 · Raw：连接提前关闭（EOF）",
		"未知测速项：HTTP 401：认证失败",
	}
	if !slices.Equal(failures, want) {
		t.Fatalf("unexpected historical failures: %q", failures)
	}
	if summary := probeFailureSummary(failures); !strings.Contains(summary, want[0]) || !strings.Contains(summary, "另有 6 项失败") {
		t.Fatalf("missing first failure or remaining count: %s", summary)
	}
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 720)
	defer tt.Close()
	for _, failure := range want {
		if !tt.HasText("测速时 · " + failure) {
			t.Fatalf("missing historical failure: %s", failure)
		}
	}
	if tt.HasText("private-value") || tt.HasText("12:34") || tt.HasText("可尝试 socks5://") {
		t.Fatal("history exposed a private value or stale advice")
	}
}

func TestProbeMirrorFailureSummary(t *testing.T) {
	const name = "github_pat_private\nhttps://private-value@mirror.invalid"
	mirrors := []transport.Endpoint{{Name: name, Raw: true}}
	results := map[string]transport.Measurement{name + "/raw": {Err: "域名解析失败"}}
	if got := probeFailureSummary(probeFailures(results, mirrors)); got != "镜像 1 · Raw：域名解析失败" {
		t.Fatalf("unsafe mirror name in status: %q", got)
	}
}

func TestProbeSettingsHistory(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	platform.DataDir = t.TempDir()
	cfg := defaultSettings()
	cfg.TimeoutSeconds = 2
	cfg.Timings = map[string]transport.Measurement{"api": {MS: 23}}
	cfg.TimingsAt = time.Date(2025, 12, 31, 23, 58, 7, 0, time.UTC)
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	a.probeQuota = "GitHub API（匿名）剩余 1/60"
	tt := ui.NewTester(a.view, 940, 720)
	defer tt.Close()
	label := "上次测速 · " + cfg.TimingsAt.Local().Format(time.DateTime)
	must(t, tt.Click("保存设置"))
	var saved transport.Settings
	must(t, storage.LoadJSON(configFile(), &saved))
	if !tt.HasExactText(label) || !saved.TimingsAt.Equal(cfg.TimingsAt) || saved.Timings["api"].MS != 23 {
		t.Fatal("saving unchanged settings should preserve the last probe and its local completion time")
	}
	must(t, tt.Click("请求超时输入框"))
	tt.Type("3")
	must(t, tt.Click("保存设置"))
	var changed transport.Settings
	must(t, storage.LoadJSON(configFile(), &changed))
	if changed.TimeoutSeconds == cfg.TimeoutSeconds || !changed.TimingsAt.IsZero() || len(changed.Timings) != 0 || a.probeQuota != "" {
		t.Fatal("changing the request timeout should invalidate all probe history")
	}
	if !tt.HasExactText("尚未测速") || tt.HasText(label) || tt.HasText("时间未知") {
		t.Fatal("empty results should not display a measurement time")
	}
}

func TestProbeCompletionTime(t *testing.T) {
	for _, tc := range []struct {
		level  string
		status int
	}{{"提示", 200}, {"失败", 503}} {
		t.Run(tc.level, func(t *testing.T) {
			n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
				if r.URL.Host == "api.github.com" {
					return tc.status, nil, "[]"
				}
				return 503, nil, ""
			})
			a := newDesktop(n.cfg)
			started := time.Now()
			apply, _, err := a.measureRoutes(t.Context(), n)
			finished := time.Now()
			must(t, err)
			apply()
			var saved transport.Settings
			must(t, storage.LoadJSON(configFile(), &saved))
			if level, _ := probeSummary(saved.Timings); level != tc.level || saved.TimingsAt.Before(started) || saved.TimingsAt.After(finished) || !saved.TimingsAt.Equal(a.cfg.TimingsAt) {
				t.Fatalf("unexpected probe result %s at %v", level, saved.TimingsAt)
			}

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			apply, _, err = a.measureRoutes(ctx, n)
			if !errors.Is(err, context.Canceled) || apply != nil {
				t.Fatal("cancelled probe should not publish partial measurements")
			}
			var after transport.Settings
			must(t, storage.LoadJSON(configFile(), &after))
			if !after.TimingsAt.Equal(saved.TimingsAt) || !a.cfg.TimingsAt.Equal(saved.TimingsAt) {
				t.Fatal("cancelled probe changed the previous completion time")
			}
		})
	}
}
