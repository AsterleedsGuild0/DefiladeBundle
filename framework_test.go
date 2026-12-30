package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seFixture(t *testing.T, version string) string {
	dir := t.TempDir()
	writeFile(t, dir, seDLL, "MZ"+version)
	writeFile(t, dir, seDir+"core/DefiladeSE.gd", `const SE_VERSION := "`+version+`"`)
	writeFile(t, dir, seDir+"core/DefiladeAPI.gd", "api")
	writeFile(t, dir, seDir+"ui/ModMenu.gd", "menu")
	writeFile(t, dir, "mods/example_tactical_tweaks/mod.json", `{}`)
	return dir
}
func doAction(t *testing.T, s state, action string, ids ...string) state {
	t.Helper()
	n := network{}
	p, e := n.build(t.Context(), s, action, ids, nil, loader{API: 2}, action == clean)
	must(t, e)
	return applyPlan(t, p)
}
func TestManualSEInventory(t *testing.T) {
	root, user := seFixture(t, "1.3.2"), t.TempDir()
	writeFile(t, root, "mods/zombie_mode/mod.json", `{"id":"zombie_mode","name":"Low Tide","version":"0.60.0","entry":"boot.gd"}`)
	writeFile(t, root, "mods/zombie_mode/saves/slot", "save")
	writeFile(t, root, "mods/bad/mod.json", "{")
	writeFile(t, root, "mods/wrapper/second/managed/mod.json", `{"id":"managed"}`)
	writeFile(t, user, "mods/old/mod.json", `{"id":"zombie_mode","version":"0.10.0"}`)
	writeFile(t, user, "mods/wrapper/extra/mod.json", "\xef\xbb\xbf"+`{"name":"Extra"}`)
	must(t, os.Remove(filepath.Join(root, "mods/example_tactical_tweaks/mod.json")))
	s := empty(root)
	s.Components[seCore+"managed"] = component{"Managed", localSource, "v1.0.0"}
	a := newDesktop(defaultSettings())
	a.local = s
	a.manual = findExternal(s, user)
	if len(a.manual) != 3 || a.manual[seCore].Version != "v1.3.2" || a.manual[seCore+"extra"].rel != "mods/wrapper/extra" || a.manual[seCore+"zombie_mode"].Version != "v0.60.0" {
		t.Fatal(a.manual)
	}
	a.loaderFilter.Set("DefiladeSE")
	a.filter.Set("已安装")
	tt := ui.NewTester(a.view, 1060, 720)
	must(t, tt.Click("全选可见项"))
	if !tt.HasText("Low Tide") || !tt.HasText("手动安装") || !tt.HasText("已选 1 / 1") || len(a.plugins()) != 1 {
		t.Fatal("manual rows missing or selected for batch action")
	}
	a.query.Set("zombie_mode")
	tt.Frame()
	if !tt.HasText("Low Tide") || tt.HasText("卸载") || !tt.HasText("打开目录") {
		t.Fatal("wrong manual row actions")
	}
	must(t, tt.Click(pages[1]))
	if !tt.HasText("手动安装 v1.3.2") || tt.HasText("卸载 SE") {
		t.Fatal("external loader taken over")
	}
	must(t, os.Remove(filepath.Join(root, "mods/zombie_mode/mod.json")))
	if next := findExternal(s, user); next[seCore+"zombie_mode"].root != user {
		t.Fatal("stale directory after rescan")
	}
	expect(t, root, "mods/zombie_mode/saves/slot", "save")
}
func TestFrameworkSwitchAndTransfer(t *testing.T) {
	before := dataDir
	defer func() { dataDir = before }()
	dataDir = t.TempDir()
	root, p := fixture(t)
	writeFile(t, root, seDLL, "stock")
	s := applyPlan(t, p)
	s = doAction(t, s, localImport, seFixture(t, "1.3.2"))
	if len(s.Components) != 2 {
		t.Fatal("bundled example installed")
	}
	s = doAction(t, s, switchMode, seCore)
	expect(t, root, dll, "original")
	expect(t, root, seDLL, "MZ1.3.2")
	s = doAction(t, s, switchMode, coreID)
	expect(t, root, dll, "loader")
	expect(t, root, seDLL, "stock")
	s = doAction(t, s, localImport, seFixture(t, "1.3.3"))
	expect(t, root, seDLL, "stock")
	s = doAction(t, s, switchMode)
	archive := filepath.Join(t.TempDir(), "backup.zip")
	must(t, exportData(t.Context(), archive, defaultSettings()))
	dataDir = t.TempDir()
	_, e := importData(t.Context(), archive, defaultSettings(), nil)
	must(t, e)
	s, e = readState(root)
	must(t, e)
	s = doAction(t, s, switchMode, coreID, seCore)
	expect(t, root, dll, "loader")
	expect(t, root, seDLL, "MZ1.3.3")
	writeFile(t, root, seDir+"ui/ModMenu.gd", "broken")
	writeFile(t, root, seDLL, "stock")
	s = doAction(t, s, repair, seCore)
	expect(t, root, seDir+"ui/ModMenu.gd", "menu")
	expect(t, root, seDLL, "MZ1.3.3")
	s = doAction(t, s, uninstall, coreID)
	expect(t, root, dll, "original")
	expect(t, root, seDLL, "MZ1.3.3")
	if !inspectBackup(s, loader{}).Ready {
		t.Fatal("SE-only restore unavailable")
	}
	writeFile(t, root, "mods/unknown/mod.json", "{}")
	if newPlan(s).drop([]string{seCore}, false) == nil {
		t.Fatal("removed core under external mod")
	}
	must(t, os.Remove(filepath.Join(root, "mods/unknown/mod.json")))
	doAction(t, s, uninstall, seCore)
	expect(t, root, seDLL, "stock")
}
func TestSEDependencyAndSaveProtection(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	dir := t.TempDir()
	writeFile(t, dir, "mods/child/mod.json", `{"id":"child","version":"1.0.0","entry":"boot.gd","depends":["base"]}`)
	writeFile(t, dir, "mods/child/boot.gd", "script")
	writeFile(t, dir, "mods/child/saves/slot", "pack")
	writeFile(t, dir, "mods/child/config.json", "defaults")
	writeFile(t, root, "mods/child/config.json", "custom")
	writeFile(t, root, "mods/child/saves/slot", "save")
	n := network{}
	s = doAction(t, s, localImport, seFixture(t, "1.3.2"))
	if _, e := n.build(t.Context(), s, localImport, []string{dir}, nil, loader{}, false); e == nil || !strings.Contains(e.Error(), "base") {
		t.Fatalf("missing dependency: %v", e)
	}
	writeFile(t, dir, "mods/base/mod.json", `{"id":"base","version":"1.0.0","packs":["data.pck"]}`)
	writeFile(t, dir, "mods/base/data.pck", "data")
	s = doAction(t, s, localImport, dir)
	if newPlan(s).drop([]string{seCore + "base"}, false) == nil {
		t.Fatal("orphaned child")
	}
	writeFile(t, dir, "mods/child/mod.json", `{"id":"child","version":"1.1.0","entry":"boot.gd","depends":["base"]}`)
	writeFile(t, dir, "mods/child/boot.gd", "updated")
	s = doAction(t, s, localImport, filepath.Join(dir, "mods/child"))
	expect(t, root, "mods/child/boot.gd", "updated")
	s = doAction(t, s, uninstall, seCore)
	expect(t, root, dll, "loader")
	expect(t, root, "mods/child/config.json", "custom")
	expect(t, root, "mods/child/saves/slot", "save")
	if _, e := os.Stat(filepath.Join(root, seDLL)); !os.IsNotExist(e) {
		t.Fatal("new DLL left behind")
	}
	must(t, integrity(s))
}
func TestSESourceAndLocalDFL(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	dir := t.TempDir()
	writeFile(t, dir, "dfl/plugins/test/plugin.json", `{"id":"test","name":"Local","version":"1.0.0","api":2}`)
	writeFile(t, dir, "dfl/plugins/test/main.gd", "dfl script")
	s = doAction(t, s, localImport, dir, seFixture(t, "1.3.2"))
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, text := range map[string]string{"mod.json": `{"id":"test","version":"1.0.0","entry":"boot.gd"}`, "boot.gd": "SE script"} {
		w, e := z.Create(name)
		must(t, e)
		_, e = w.Write([]byte(text))
		must(t, e)
	}
	must(t, z.Close())
	hash := digest(buf.Bytes())
	writeFile(t, dataDir, "cache/"+hash, buf.String())
	n, e := connect(defaultSettings(), func(string, float64) {})
	must(t, e)
	defer n.client.CloseIdleConnections()
	for _, minVer := range []string{"v1.4.0", "v1.3.2"} {
		writeFile(t, dir, "source.json", fmt.Sprintf(`{"schemaVersion":1,"name":"Mods","mods":[{"id":"test","name":"Demo","framework":"DefiladeSE","minSE":%q,"provider":"https","url":"https://example.com/test.zip","version":"v1.0.0","size":%d,"sha256":%q}]}`, minVer, buf.Len(), hash))
		src, e := n.source(t.Context(), filepath.Join(dir, "source.json"))
		must(t, e)
		m := src.Mods[0]
		c, e := n.latest(t.Context(), m)
		must(t, e)
		q, e := n.build(t.Context(), s, install, []string{m.ID}, map[string]item{m.ID: {Mod: m, Latest: c}}, loader{}, false)
		if minVer == "v1.4.0" {
			if e == nil || !strings.Contains(e.Error(), minVer) {
				t.Fatalf("version guard: %v", e)
			}
			continue
		}
		must(t, e)
		s = applyPlan(t, q)
	}
	expect(t, root, "mods/test/boot.gd", "SE script")
	expect(t, root, "dfl/plugins/test/main.gd", "dfl script")
	a := newDesktop(defaultSettings())
	a.local = s
	a.game.Set(root)
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click(pages[1]))
	if !tt.HasText("仅 DefiladeSE") || !tt.HasText("停用 DFL") || !tt.HasText("同时启用") {
		t.Fatal("missing profiles")
	}
	s = doAction(t, s, clean)
	if len(s.Components) != 0 {
		t.Fatal("components left behind")
	}
}
