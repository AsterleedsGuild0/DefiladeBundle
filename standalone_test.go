package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStandaloneLifecycle(t *testing.T) {
	root, _ := fixture(t)
	for id, spec := range standalone {
		original := spec
		t.Cleanup(func() { standalone[id] = original })
		spec.hash = digest([]byte("known " + id))
		standalone[id] = spec
		writeFile(t, root, spec.loader, "known "+id)
		writeFile(t, root, spec.dir+"/"+spec.entry, "script")
	}
	writeFile(t, root, "defilade_zh/VERSION", "v0.5.0\n")
	writeFile(t, root, "defilade_zh/config.cfg", "lang")
	writeFile(t, root, "mods/defilade_solo_trainer/core/version_info.gd", `const PLUGIN_VERSION := "1.7.15-281"`)
	writeFile(t, root, "mods/defilade_solo_trainer/mod.cfg", "key")
	writeFile(t, root, "mods/defilade_solo_trainer/custom.gd", "custom")
	writeFile(t, root, "hid.dll", "unknown")
	s := empty(root)
	s, err := adoptSE(s, findExternal(s, ""))
	if err == nil || s.Components[zhID].Version != "" || s.Components[trainerID].Version != "v1.7.15-281" {
		t.Fatal("unrecognized DLL was claimed or blocked independent adoption", s.Components, err)
	}
	writeFile(t, root, "hid.dll", "known "+zhID)
	s, err = adoptSE(s, findExternal(s, ""))
	must(t, err)
	s = doAction(t, s, toggleStandalone, trainerID)
	if _, err := os.Stat(filepath.Join(root, "avrt.dll")); !os.IsNotExist(err) || len(findExternal(s, "")) != 0 {
		t.Fatal("disabled trainer still active or re-adopted")
	}
	expect(t, root, "hid.dll", "known "+zhID)
	must(t, integrity(s))
	a := newDesktop(defaultSettings())
	a.local = s
	tt := ui.NewTester(a.view, 1060, 720)
	must(t, tt.Click(allLoaders))
	must(t, tt.Click(standaloneLabel))
	if !tt.HasText("已停用") || !tt.HasText("游戏汉化补丁") || !tt.HasText("单人训练器") || tt.HasText("多人扩容") {
		t.Fatal("standalone filter or status incorrect")
	}
	must(t, tt.Click(pages[1]))
	if !tt.HasText("avrt.dll") || !tt.HasText("hid.dll") {
		t.Fatal("missing independent loaders")
	}
	writeFile(t, root, "avrt.dll", "unrelated")
	if newPlan(s).toggleMod([]string{trainerID}) == nil || newPlan(s).drop([]string{trainerID}, true) == nil {
		t.Fatal("foreign DLL replacement allowed")
	}
	must(t, os.Remove(filepath.Join(root, "avrt.dll")))
	s = doAction(t, s, toggleStandalone, trainerID)
	expect(t, root, "avrt.dll", "known "+trainerID)
	s = doAction(t, s, toggleStandalone, zhID)
	s = doAction(t, s, clean)
	if len(s.Components) != 0 {
		t.Fatal(s.Components)
	}
	for _, name := range []string{"hid.dll", "avrt.dll", "defilade_zh/bootstrap.gd", "mods/defilade_solo_trainer/main.gd"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal(name)
		}
	}
	expect(t, root, "defilade_zh/config.cfg", "lang")
	expect(t, root, "mods/defilade_solo_trainer/mod.cfg", "key")
	expect(t, root, "mods/defilade_solo_trainer/custom.gd", "custom")
}

func TestRiptideReplacementAndRestore(t *testing.T) {
	root, p := fixture(t)
	s := doAction(t, applyPlan(t, p), localImport, seFixture(t, "1.3.2"))
	const dir = "mods/zombie_mode/"
	const id = seCore + "zombie_mode"
	const old = `{"id":"zombie_mode","name":"Low Tide","version":"0.60.0","entry":"boot.gd"}`
	for _, base := range []string{dir, riptideBackup + dir} {
		writeFile(t, root, base+"mod.json", old)
		writeFile(t, root, base+"boot.gd", "original")
	}
	s, err := adoptSE(s, findExternal(s, ""))
	must(t, err)
	writeFile(t, root, riptideDir+"/state.json", "\xef\xbb\xbf"+`{"schemaVersion":1,"packageId":"riptide-defilade","packageVersion":"1.3.4","status":"installed"}`)
	writeFile(t, root, riptideBackup+dir+"saves/slot", "old")
	writeFile(t, root, dir+"saves/slot", "progress")
	writeFile(t, root, dir+"mod.json", `{"id":"zombie_mode","name":"逆潮","version":"0.57.5-riptide.7","entry":"new.gd"}`)
	next, err := adoptSE(s, findExternal(s, ""))
	if err == nil || next.Generation != s.Generation {
		t.Fatal("accepted incomplete replacement")
	}
	writeFile(t, root, dir+"new.gd", "new")
	s, err = adoptSE(s, findExternal(s, ""))
	must(t, err)
	if s.Components[id].Version != "v0.57.5-riptide.7" || s.Components[id].Name != "逆潮" || s.Files[dir+"new.gd"].ID != id {
		t.Fatal(s.Components)
	}
	a := newDesktop(defaultSettings())
	a.local = s
	a.health.Set(inspectBackup(s, loader{}))
	a.items[id] = item{Mod: mod{ID: id, Name: "Low Tide"}, Latest: candidate{Version: "v0.60.0"}}
	tt := ui.NewTester(a.view, 1060, 720)
	if !tt.HasText("逆潮") || tt.HasText("Low Tide") || a.items[id].upgrade(s.Components[id], s.Details[id]) {
		t.Fatal("conflicting source presented as upgrade")
	}
	a.page.Set(pages[2])
	tt.Frame()
	if !tt.HasText(restoreRiptide) || !tt.HasText("v1.3.4") {
		t.Fatal("missing restore action")
	}
	s = doAction(t, s, restoreRiptide)
	must(t, integrity(s))
	expect(t, root, dir+"boot.gd", "original")
	expect(t, root, dir+"saves/slot", "progress")
	expect(t, root, riptideBackup+dir+"saves/slot", "old")
	if s.Components[id].Version != "v0.60.0" {
		t.Fatal(s.Components)
	}
	writeFile(t, root, dir+"boot.gd", "edited")
	if len(findExternal(s, "")) != 0 || integrity(s) == nil {
		t.Fatal("silent re-adoption of edited script")
	}
}
