package app

import (
	"archive/zip"
	"bytes"
	"errors"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"testing"
)

func TestAdoptSEWithoutOriginal(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	root := filepath.Join(t.TempDir(), "steamapps/common/Defilade")
	must(t, os.MkdirAll(filepath.Dir(root), 0700))
	must(t, os.Rename(seFixture(t, "1.3.2"), root))
	writeFile(t, root, "Defilade.exe", "game")
	writeFile(t, root, platform.DLL, "original")
	writeFile(t, root, seDLL, "MZ DefiladeSE")
	writeFile(t, root, "libsentry_orig.dll", "MZ unknown")
	must(t, os.Remove(filepath.Join(root, "mods/example_tactical_tweaks/mod.json")))
	dir := "mods/wrapper/tide/"
	writeFile(t, root, dir+"mod.json", `{"id":"zombie_mode","name":"Low Tide","version":"0.60.0","entry":"boot.gd"}`)
	writeFile(t, root, dir+"boot.gd", "script")
	for _, v := range []string{"saves/run.sav", "config.json", "net_report.json", "hang_report.json", "other.json", "logs/debug.log", "custom.txt"} {
		writeFile(t, root, dir+v, "personal")
	}
	user := platform.UserModRoot(root)
	writeFile(t, user, "mods/second/mod.json", `{"id":"second","version":"1.0.0","depends":["zombie_mode"]}`)
	writeFile(t, user, "mods/second/main.gd", "mod")
	s := empty(root)
	s, e := adoptSE(s, findExternal(s, user))
	must(t, e)
	s, e = readState(root)
	must(t, e)
	must(t, integrity(s))
	if len(s.Components) != 3 || !s.SENeedsOriginal || inspectBackup(s, loader{}).Ready {
		t.Fatal("untrusted original allowed")
	}
	next, e := adoptSE(s, findExternal(s, user))
	must(t, e)
	if next.Generation != s.Generation {
		t.Fatal("repeated adoption")
	}
	if !errors.Is(newPlan(s).switchLoaders(nil), errSEBackup) || !errors.Is(newPlan(s).drop([]string{kinds.SE}, true), errSEBackup) {
		t.Fatal("unprotected loader")
	}
	if newPlan(s).drop([]string{kinds.SE + "zombie_mode"}, false) == nil {
		t.Fatal("orphaned dependent mod")
	}
	a := newDesktop(defaultSettings())
	a.local = s
	a.loaderFilter.Set("DefiladeSE")
	a.filter.Set("已安装")
	tt := ui.NewTester(a.view, 1060, 720)
	must(t, tt.Click("全选可见项"))
	if !tt.HasText("已选 2 / 2") || !tt.HasText("Low Tide") {
		t.Fatal("adopted mods not selectable")
	}
	must(t, tt.Click(widgets.Pages[1]))
	if tt.HasText("卸载 SE") || !tt.HasText("缺少可信") {
		t.Fatal("unsafe restore UI")
	}
	s = doAction(t, s, uninstall, kinds.SE+"second")
	if _, e = os.Stat(filepath.Join(user, "mods/second/main.gd")); !os.IsNotExist(e) {
		t.Fatal("user-data mod not removed")
	}
	update := t.TempDir()
	writeFile(t, update, "mod.json", `{"id":"zombie_mode","version":"0.61.0","entry":"boot.gd"}`)
	writeFile(t, update, "boot.gd", "upgrade")
	s = doAction(t, s, localImport, update)
	expect(t, root, dir+"boot.gd", "upgrade")
	must(t, integrity(s))
	writeFile(t, root, dir+"boot.gd", "changed")
	if integrity(s) == nil {
		t.Fatal("missed edited script")
	}
	writeFile(t, root, dir+"boot.gd", "upgrade")
	doAction(t, s, uninstall, kinds.SE+"zombie_mode")
	expect(t, root, seDLL, "MZ DefiladeSE")
	expect(t, root, "libsentry_orig.dll", "MZ unknown")
	for _, v := range []string{"saves/run.sav", "config.json", "net_report.json", "hang_report.json", "other.json", "logs/debug.log", "custom.txt"} {
		expect(t, root, dir+v, "personal")
	}
}

func TestAdoptFromMatchingArchive(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	s = doAction(t, s, localImport, seFixture(t, "1.3.2"))
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for k, v := range map[string]string{"mod.json": `{"id":"demo","version":"1.0.0"}`, "main.gd": "mod", "catalog.json": "data"} {
		writeFile(t, root, "mods/demo/"+k, v)
		w, e := z.Create(k)
		must(t, e)
		_, e = w.Write([]byte(v))
		must(t, e)
	}
	must(t, z.Close())
	writeFile(t, root, "mods/demo.zip", b.String())
	writeFile(t, root, "mods/demo/local.gd", "custom")
	s, e := adoptSE(s, findExternal(s, ""))
	must(t, e)
	s = doAction(t, s, uninstall, kinds.SE+"demo")
	expect(t, root, "mods/demo/local.gd", "custom")
	if _, e = os.Stat(filepath.Join(root, "mods/demo/catalog.json")); !os.IsNotExist(e) {
		t.Fatal("missed archive resource")
	}
}
