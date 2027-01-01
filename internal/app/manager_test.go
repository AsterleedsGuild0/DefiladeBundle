package app

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func writeFile(t *testing.T, root, name, value string) {
	t.Helper()
	must(t, storage.AtomicWrite(filepath.Join(root, name), strings.NewReader(value)))
}
func expect(t *testing.T, root, name, value string) {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(root, name))
	must(t, e)
	if string(b) != value {
		t.Fatalf("%s: %q", name, b)
	}
}
func fixture(t *testing.T) (string, *plan) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "Defilade.exe", "game")
	writeFile(t, root, platform.DLL, "original")
	p := newPlan(empty(root))
	d := loader{Revision: 1, API: 2, Originals: []string{storage.Digest([]byte("original"))}, Files: map[string]string{platform.DLL: storage.Digest([]byte("loader"))}}
	must(t, p.loader(d, map[string][]byte{platform.DLL: []byte("loader"), marker: {}, "dfl/core.gd": []byte("core")}, false))
	return root, p
}
func applyPlan(t *testing.T, p *plan) state {
	t.Helper()
	must(t, p.commit(t.Context(), func(q string, _ float64) { t.Log(q) }))
	s, e := readState(p.old.Root)
	must(t, e)
	return s
}
func TestSteam(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, a, "steamapps/libraryfolders.vdf", fmt.Sprintf(`"path" %q`, b))
	writeFile(t, b, "steamapps/appmanifest_5246700.acf", `"installdir" "游戏"`)
	root := filepath.Join(b, "steamapps/common/游戏")
	writeFile(t, root, "Defilade.exe", "exe")
	writeFile(t, root, platform.DLL, "dll")
	if !slices.Equal(platform.SteamGames(a, b), []string{root}) {
		t.Fatal("library or deduplication failed")
	}
	if !platform.SteamInstall(root, platform.SteamGames(a)) || platform.SteamInstall(root, nil) {
		t.Fatal("Steam launch must match a detected library")
	}
	fallback := filepath.Join(b, "steamapps/common/Defilade")
	writeFile(t, fallback, platform.Executable, "exe")
	writeFile(t, fallback, platform.DLL, "dll")
	must(t, os.Remove(filepath.Join(b, "steamapps/appmanifest_5246700.acf")))
	if platform.SteamInstall(fallback, platform.SteamGames(a)) {
		t.Fatal("default directory alone must not trigger Steam")
	}
	if _, e := platform.Path(a); e == nil {
		t.Fatal("accepted non-game folder")
	}
}
func TestLaunchRoutes(t *testing.T) {
	root := t.TempDir()
	for _, system := range []string{"windows", "linux"} {
		for _, err := range []error{nil, errors.New("no handler")} {
			var uri string
			msg := startGame(root, true, system, func(target string) error {
				uri = target
				return err
			})
			if uri != "steam://rungameid/5246700" || !strings.Contains(msg, "Steam") || strings.Contains(msg, "no handler") != (err != nil) {
				t.Fatal(system, uri, msg)
			}
		}
	}
	if msg := startGame(root, false, "linux", nil); !strings.Contains(msg, "暂不支持") {
		t.Fatal(msg)
	}
	if msg := startGame(root, false, "windows", nil); !strings.Contains(msg, platform.Executable) {
		t.Fatal(msg)
	}
}

func TestLaunchButton(t *testing.T) {
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 940, 640)
	if tt.HasText("启动游戏") {
		t.Fatal("launch without a selected game")
	}
	a.local = empty(t.TempDir())
	a.invalidate()
	tt.SetScale(1.5)
	change, ok := tt.Find("更改目录")
	launch, found := tt.Find("启动游戏")
	if !ok || !found || change.X+change.W > launch.X || launch.X+launch.W > 940 {
		t.Fatal(change, launch)
	}
	a.busy.Set(true)
	tt.Click("启动游戏")
	if a.status.Peek() != "就绪" {
		t.Fatal("launched while busy")
	}
	a.busy.Set(false)
	must(t, tt.Click("启动游戏"))
	if !strings.Contains(a.status.Peek(), platform.Executable) {
		t.Fatal(a.status.Peek())
	}
}

func TestRoundTrip(t *testing.T) {
	root, p := fixture(t)
	for _, q := range []string{"version.dll", "BepInEx/plugins/other.dll", "report.zip", report} {
		writeFile(t, root, q, "prior")
	}
	for _, m := range official {
		files := map[string][]byte{"dfl/plugins/" + m.ID + "/main.gd": []byte(m.ID)}
		if m.ID == "dynamic_teams" {
			files[teamsConfig] = []byte("setting")
		}
		if m.ID == "battle_reports" {
			files[report] = []byte("html")
		}
		must(t, p.put(m.ID, component{m.Name, "官方", "v1.0.0"}, files, false))
	}
	s := applyPlan(t, p)
	expect(t, root, marker, "")
	expect(t, root, backupDLL, "original")
	must(t, integrity(s))
	writeFile(t, root, teamsConfig, "custom")
	q := newPlan(s)
	must(t, q.drop([]string{"dynamic_teams", "battle_reports"}, false))
	s = applyPlan(t, q)
	expect(t, root, "dfl/plugins/defilade_optimizer/main.gd", "defilade_optimizer")
	expect(t, root, "dfl/plugins/defilade_lobby_ui/main.gd", "defilade_lobby_ui")
	expect(t, root, teamsConfig, "custom")
	expect(t, root, report, "prior")
	expect(t, root, platform.DLL, "loader")
	writeFile(t, root, "dfl/plugins/external/main.gd", "outside")
	n := network{}
	if _, e := n.build(t.Context(), s, clean, nil, nil, loader{}, true); e == nil {
		t.Fatal("unknown plugin was ignored")
	}
	expect(t, root, "dfl/plugins/external/main.gd", "outside")
	must(t, os.RemoveAll(filepath.Join(root, "dfl/plugins/external")))
	c, e := n.build(t.Context(), s, clean, nil, nil, loader{}, true)
	must(t, e)
	applyPlan(t, c)
	expect(t, root, platform.DLL, "original")
	for _, q := range []string{"version.dll", "BepInEx/plugins/other.dll", "report.zip", report} {
		expect(t, root, q, "prior")
	}
	if _, e = os.Stat(gameStore(root)); !os.IsNotExist(e) {
		t.Fatal("AppData installation still present")
	}
	for _, q := range []string{"dfl", ".DefiladeManager", backupDLL} {
		if _, e = os.Stat(filepath.Join(root, q)); !os.IsNotExist(e) {
			t.Fatalf("left %s", q)
		}
	}
}
func TestCancelAndRecover(t *testing.T) {
	root, p := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := p.commit(ctx, func(_ string, f float64) {
		if f > 0 {
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	expect(t, root, platform.DLL, "original")
	if pending(root) {
		t.Fatal("journal not removed")
	}
	j, e := p.prepare()
	must(t, e)
	must(t, storage.SaveJSON(filepath.Join(gameStore(root), journalFile), j))
	for _, c := range j.Changes {
		must(t, replace(p.old, c, p.payload[c.Path]))
	}
	must(t, recoverPlan(root))
	expect(t, root, platform.DLL, "original")
	if _, e = os.Stat(filepath.Join(root, backupDLL)); !os.IsNotExist(e) {
		t.Fatal("unexpected backup")
	}
}
func TestProtectChangedLoader(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	writeFile(t, root, platform.DLL, "steam")
	if newPlan(s).drop([]string{kinds.DFL}, true) == nil {
		t.Fatal("accepted unknown dll")
	}
	expect(t, root, platform.DLL, "steam")
	writeFile(t, root, platform.DLL, "loader")
	writeFile(t, gameStore(root), blobs+s.Files[platform.DLL].Original, "bad")
	if newPlan(s).drop([]string{kinds.DFL}, true) == nil {
		t.Fatal("accepted corrupt backup")
	}
	expect(t, root, platform.DLL, "loader")
}
func TestArchiveAndVersion(t *testing.T) {
	_, e := parseLoader(resources.Baseline)
	must(t, e)
	for _, bad := range []string{"../evil", "C:/escape", "x/CON", "x/../y", "x/a:stream", `x\y`, "x/file.", "dfl/./file"} {
		if platform.SafePath(bad) {
			t.Error(bad)
		}
	}
	for _, bad := range []string{"v1.0", "v1.0.0-test", "v1.0.0", "vx.2.3"} {
		if newer(bad, "v1.0.0") {
			t.Error(bad)
		}
	}
	m := official[1]
	prefix := "dfl/plugins/" + m.ID + "/"
	for _, extra := range []string{"version.dll", "../escape", prefix + "MAIN.gd"} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for name, content := range map[string]string{prefix + "main.gd": "script", prefix + "plugin.json": `{"id":"defilade_optimizer","api":2,"version":"1.0.0"}`, extra: "extra"} {
			f, e := w.Create(name)
			must(t, e)
			_, e = f.Write([]byte(content))
			must(t, e)
		}
		must(t, w.Close())
		p := filepath.Join(t.TempDir(), "x.zip")
		must(t, os.WriteFile(p, b.Bytes(), 0600))
		files, e := extract(p, m, "v1.0.0")
		if extra == "version.dll" {
			must(t, e)
			if len(files) != 2 {
				t.Fatal(files)
			}
			if _, e = extract(p, m, "v2.0.0"); e == nil {
				t.Fatal("accepted mismatched version")
			}
		} else if e == nil {
			t.Fatal(extra)
		}
	}
}
func TestDownloadIntegrity(t *testing.T) {
	orig := platform.DataDir
	platform.DataDir = t.TempDir()
	defer func() { platform.DataDir = orig }()
	data := "mod"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "mod") }))
	defer server.Close()
	n := network{client: server.Client(), blocked: map[string]bool{}, progress: func(s string, f float64) { t.Log(s, f) }}
	a := candidate{URL: server.URL, Size: 3, Hash: storage.Digest([]byte("bad"))}
	if _, e := n.download(t.Context(), a, "release"); !errors.Is(e, badHash) {
		t.Fatal(e)
	}
	a.Hash = storage.Digest([]byte(data))
	p, e := n.download(t.Context(), a, "release")
	must(t, e)
	expect(t, filepath.Dir(p), filepath.Base(p), data)
	n.cfg = transport.Settings{Strategy: "GH-Proxy", NetworkVersion: 1}
	normalize(&n.cfg)
	if n.routes("https://github.com/o/r", "release")[0].Address != "https://gh-proxy.com/" || len(n.routes("https://other.example/o/r", "release")) != 1 {
		t.Fatal("mirror routing")
	}
}
func TestDefaultRoutes(t *testing.T) {
	c := defaultSettings()
	normalize(&c)
	n := network{cfg: c}
	asset := "https://github.com/o/r/releases/download/v1/file.zip"
	if c.Mode != transport.Direct || len(n.routes(asset, "release")) != 1 || len(c.Mirrors) != 4 {
		t.Fatal("unexpected default route")
	}
	n.cfg.Strategy = transport.Automatic
	n.cfg.Timings = map[string]transport.Measurement{"EdNovas/release": {MS: 4}, transport.Only + "/release": {MS: 8}}
	if n.routes(asset, "release")[0].Name != "EdNovas" || len(n.routes("https://raw.githubusercontent.com/o/r/file", "raw")) != 2 {
		t.Fatal("mirror selection")
	}
	if len(n.routes("https://github.com/o/r?private=yes", "release")) != 1 {
		t.Fatal("sensitive URL routed to mirror")
	}
}
func TestLoaderUpdateNotice(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.local = empty(t.TempDir())
	a.dfl.Revision = 2
	tt := ui.NewTester(a.view, 1060, 720)
	for _, installed := range []int{0, 2, 3, 1} {
		a.local.Revision = installed
		a.invalidate()
		tt.Frame()
		if tt.HasText("DFL 可更新至 r2") != (installed == 1) {
			t.Fatalf("wrong update notice for r%d", installed)
		}
	}
	a.local.Components["dfl"] = component{Name: "DFL", Version: "r1"}
	must(t, tt.Click("DFL 可更新至 r2"))
	if !tt.HasText("更新 r2") || !tt.HasText("r1") {
		t.Fatal("loader page missing upgrade details")
	}
}

func TestCompactManagementScale(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.local.Root = t.TempDir()
	tt := ui.NewTester(a.view, 940, 640)
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		tt.SetScale(scale)
		for page, labels := range [][]string{
			{"多人扩容", "内置直装", "安装"},
			{"DefiladeSE", "手动导入", "获取安装包", "手动安装"},
		} {
			a.page.Set(widgets.Pages[page])
			tt.Frame()
			right := float32(0)
			for _, label := range labels {
				box, ok := tt.Find(label)
				if !ok || box.W <= 0 || box.X < right || box.X+box.W > 940 {
					t.Fatalf("scale %v: %s %v after %v", scale, label, box, right)
				}
				right = box.X + box.W
			}
		}
	}
}

func TestInstalledLoaderFilters(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.local.Revision = a.dfl.Revision
	a.local.Components["dfl"] = component{Name: "DFL", Version: fmt.Sprintf("r%d", a.dfl.Revision)}
	a.page.Set(widgets.Pages[1])
	tt := ui.NewTester(a.view, 1060, 720)
	if tt.HasText("单人训练器") || tt.HasText("更新 r") || !tt.HasText("获取安装包") || !tt.HasText("手动安装") {
		t.Fatal(tt.Texts())
	}
	must(t, tt.Click("全部状态"))
	must(t, tt.Click("未安装"))
	if tt.HasText("Defilade Framework Loader") || !tt.HasText("Hid汉化") || tt.HasText("完整性检查") {
		t.Fatal(tt.Texts())
	}
	must(t, tt.Click("未安装"))
	must(t, tt.Click("已安装"))
	must(t, tt.Click("Defilade Framework Loader 更多操作"))
	if !tt.HasText("Defilade Framework Loader") || tt.HasText("Hid汉化") || !slices.Equal(tt.Menu(), []string{"完整性检查", repair, "卸载"}) {
		t.Fatal(tt.Texts(), tt.Menu())
	}
}

func TestManagementSourceFilter(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.local.Components[kinds.SE+"tide"] = component{"Low Tide", localSource, "v1.0.0"}
	a.local.Components["found"] = component{"Found", adoptedSource, "v1.0.0"}
	a.items["community_mod"] = item{Mod: mod{ID: "community_mod", Name: "Community", Source: registrySource, Provider: "registry"}}
	a.items["custom_mod"] = item{Mod: mod{ID: "custom_mod", Name: "Custom", Source: strings.Repeat("a", 64), Provider: "github"}}
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click("全选可见项"))
	must(t, tt.Click("全部来源"))
	if slices.Contains(tt.Texts(), "第三方") || slices.Contains(tt.Menu(), "第三方") {
		t.Fatal("unexpected aggregate MOD source")
	}
	for _, pair := range [][2]string{{"手动导入", "Low Tide"}, {"社区源", "Community"}, {"自定义源", "Custom"}, {"本地识别", "Found"}} {
		must(t, tt.Click(pair[0]))
		if !tt.HasText(pair[1]) || !tt.HasText("全部  1") || a.picks[kinds.Hid].Peek() {
			t.Fatal(tt.Texts())
		}
		must(t, tt.Click(pair[0]))
	}
	must(t, tt.Click("内置"))
	if tt.HasText("Low Tide") || !tt.HasText("大厅优化") || !tt.HasText("全部  5") || !tt.HasText("已选 0 / 5") {
		t.Fatal(tt.Texts())
	}
	must(t, tt.Click(widgets.Pages[1]))
	must(t, tt.Click("全部来源"))
	must(t, tt.Click("第三方"))
	if !tt.HasText("手动安装") || tt.HasText("内置直装") {
		t.Fatal(tt.Texts())
	}
	must(t, tt.Click("第三方"))
	must(t, tt.Click("内置"))
	if tt.HasText("手动安装") || !tt.HasText("Defilade Framework Loader") || !tt.HasText("Hid汉化") {
		t.Fatal(tt.Texts())
	}
}

func TestLoaderFilter(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.local.Components[kinds.SE+"tide"] = component{"Low Tide", localSource, "v1.0.0"}
	a.local.Components[official[0].ID] = component{official[0].Name, "官方", "v1.0.0"}
	a.items[official[0].ID] = item{Mod: official[0], Latest: candidate{Version: "v1.1.0"}}
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click("全选可见项"))
	must(t, tt.Click("全部加载器"))
	must(t, tt.Click("DefiladeSE"))
	if !tt.HasText("已选 1 / 1") || !tt.HasText("Low Tide") || tt.HasText("多人扩容") || !tt.HasText("可更新  0") {
		t.Fatal("SE filter included DFL rows or counts")
	}
	a.loaderFilter.Set("DFL")
	a.filter.Set("已安装")
	tt.Frame()
	if !tt.HasText("已选 0 / 1") || !tt.HasText("多人扩容") || !tt.HasText("可更新  1") {
		t.Fatal("hidden selections survived or installed filter was ignored")
	}
	a.query.Set("tide")
	tt.Frame()
	if !tt.HasText("没有匹配的 MOD") {
		t.Fatal("search bypassed loader filter")
	}
	a.loaderFilter.Set(allLoaders)
	tt.Frame()
	if !tt.HasText("Low Tide") || !tt.HasText("全部  6") || tt.HasText("游戏汉化补丁") || tt.HasText("单人训练器") {
		t.Fatal("failed to restore all loaders")
	}
}

func TestNativeSelection(t *testing.T) {
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 1060, 720)
	must(t, tt.Click("多人扩容"))
	if !tt.HasText("已选 1 / 5") {
		t.Fatal("wrong selection")
	}
	must(t, tt.Click("全选可见项"))
	if !tt.HasText("已选 5 / 5") || !a.picks["defilade_lobby_ui"].Peek() || !a.picks[kinds.Hid].Peek() || tt.HasText("单人训练器") {
		t.Fatal("select all")
	}
	for _, page := range widgets.Pages[1:] {
		must(t, tt.Click(page))
		if a.page.Peek() != page {
			t.Fatal(page)
		}
	}
}
