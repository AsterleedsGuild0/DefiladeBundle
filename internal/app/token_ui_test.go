package app

import (
	"errors"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTokenSettings(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	for _, tc := range []struct{ token, message string }{
		{"ghp_private", "Classic"},
		{"github_pat_", "格式不正确"},
		{"github_pat_private!", "格式不正确"},
		{"unrecognized", "格式不正确"},
	} {
		// Simulate an unsupported credential loaded by the old manager. No OS keychain access.
		platform.DataDir = t.TempDir()
		cfg := defaultSettings()
		cfg.Token = tc.token
		a := newDesktop(cfg)
		tt := ui.NewTester(a.view, 940, 720)
		must(t, tt.Click(widgets.Pages[4]))
		if !tt.HasText(tc.message) || !tt.HasExactText("创建细粒度令牌") || tt.HasText("private") {
			t.Fatal("missing inline replacement guidance or exposed value")
		}
		for _, button := range []string{"保存设置", "保存并测速", "验证令牌"} {
			must(t, tt.Click(button))
			if a.busy.Peek() || !strings.Contains(a.status.Peek(), tc.message) || !strings.Contains(a.status.Peek(), "创建细粒度令牌") {
				t.Fatalf("%s did not reject unsupported credential: %s", button, a.status.Peek())
			}
			if _, err := os.Stat(configFile()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("rejected credential caused settings write")
			}
		}
		tt.Close()
	}
}

func TestConnectionUsesUnsavedTokenAndProxy(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	platform.DataDir = t.TempDir()
	var attempts atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "api.github.com:443" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected proxy request or exposed token")
		}
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	cfg := defaultSettings()
	cfg.Mode, cfg.Proxy = transport.Custom, proxy.URL
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 720)
	defer tt.Close()
	must(t, tt.Click("GitHub 令牌输入框"))
	tt.Type("github_pat_private_draft")
	must(t, tt.Click("测试连接"))
	deadline := time.Now().Add(3 * time.Second)
	for a.busy.Peek() && time.Now().Before(deadline) {
		runtime.Gosched()
		tt.Frame()
	}
	if a.busy.Peek() || attempts.Load() != 2 || len(a.activity.Peek()) != 1 || a.activity.Peek()[0].Level != "失败" {
		t.Fatalf("expected both API checks to fail through the local proxy: %d attempts, status %s", attempts.Load(), a.status.Peek())
	}
	if a.cfg.Token != "" || tt.HasText("private_draft") || !tt.HasText("匿名") || !strings.Contains(a.status.Peek(), "令牌") {
		t.Fatal("diagnostic lost a result or exposed the draft token")
	}
	if _, err := os.Stat(configFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("connection check must not save the edited settings")
	}
}
func TestTokenDraft(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	platform.DataDir = t.TempDir()
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 940, 720)
	defer tt.Close()
	must(t, tt.Click(widgets.Pages[4]))
	must(t, tt.Click("验证令牌"))
	if a.busy.Peek() || !tt.HasText("请先填写") {
		t.Fatal("blank token should not start verification")
	}
	must(t, tt.Click("保存设置"))
	if !tt.HasText("网络设置已保存") || a.cfg.Token != "" {
		t.Fatal("anonymous use should not require a token")
	}
	must(t, tt.Click("GitHub 令牌输入框"))
	tt.Type("  github_pat_private_test123  ")
	if !tt.HasText("可先验证再保存") || tt.HasText("private_test123") || a.cfg.Token != "" {
		t.Fatal("editing a masked fine-grained PAT should neither persist nor validate it")
	}
}
