package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func standaloneZIP(t *testing.T, id, version, loader string) string {
	t.Helper()
	spec := standalone[id]
	files := map[string]string{spec.loader: loader, spec.config(): "defaults", spec.dir + "/" + spec.entry: "script", "install.cmd": "not installed"}
	for _, rel := range spec.assets {
		files[spec.dir+"/"+rel] = "resource"
	}
	if id == trainerID {
		version = `const PLUGIN_VERSION := "` + version + `"`
	}
	files[spec.dir+"/"+spec.versionFile] = version
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := z.Create("release/" + name)
		must(t, err)
		_, err = w.Write([]byte(data))
		must(t, err)
	}
	must(t, z.Close())
	file := filepath.Join(t.TempDir(), "mod.zip")
	must(t, os.WriteFile(file, buf.Bytes(), 0600))
	return file
}

func TestStandalonePackages(t *testing.T) {
	root, _ := fixture(t)
	s := empty(root)
	for id, spec := range standalone {
		old := spec
		t.Cleanup(func() { standalone[id] = old })
		spec.hash = digest([]byte(id))
		standalone[id] = spec
		if _, err := readPackages(t.Context(), standaloneZIP(t, id, "1.0.0", "unknown")); err == nil {
			t.Fatal("accepted unknown DLL", id)
		}
	}
	trainer := standaloneZIP(t, trainerID, "1.7.15-281", trainerID)
	s = doAction(t, s, localImport, trainer)
	expect(t, root, "mods/defilade_solo_trainer/mod.cfg", "defaults")
	if _, err := os.Stat(filepath.Join(root, "install.cmd")); !os.IsNotExist(err) {
		t.Fatal("copied installer")
	}
	rows := builtinItems()
	n := network{}
	installZH := func(version string) state {
		file := standaloneZIP(t, zhID, version, zhID)
		h, err := hashFile(file)
		must(t, err)
		must(t, copyAtomic(file, filepath.Join(dataDir, "cache", h)))
		it := rows[zhID]
		name := "Defilade_zh-win64-" + version + ".zip"
		st, err := os.Stat(file)
		must(t, err)
		it.Latest = choose(it.Mod, []release{{Tag: version, Assets: []artifact{{Name: name, URL: "https://github.com/Minidoracat/Defilade_zh/releases/download/" + version + "/" + name, Digest: "sha256:" + h, Size: st.Size()}}}})
		rows[zhID] = it
		p, err := n.build(t.Context(), s, install, []string{trainerID, zhID}, rows, loader{}, false)
		must(t, err)
		return applyPlan(t, p)
	}
	s = installZH("v0.5.0")
	expect(t, root, "hid.dll", zhID)
	expect(t, root, "defilade_zh/fonts/NotoSansTC[wght].ttf", "resource")
	expect(t, root, "defilade_zh/patterns_zh_TW.json", "resource")
	writeFile(t, root, "defilade_zh/config.cfg", "custom")
	s = doAction(t, s, toggleStandalone, zhID)
	s = installZH("v0.5.4")
	must(t, integrity(s))
	if s.Components[zhID].Version != "v0.5.4" || !s.Disabled[zhID] || s.Revision != 0 || len(s.Components) != 2 {
		t.Fatal(s.Components)
	}
	s = doAction(t, s, toggleStandalone, zhID)
	expect(t, root, "hid.dll", zhID)
	s = doAction(t, s, clean)
	expect(t, root, "defilade_zh/config.cfg", "custom")
	expect(t, root, "mods/defilade_solo_trainer/mod.cfg", "defaults")
	expect(t, root, dll, "original")
}

func TestStandaloneSourcesUI(t *testing.T) {
	a := newDesktop(defaultSettings())
	a.loaderFilter.Set(frameworkName(trainerID))
	tt := ui.NewTester(a.view, 940, 640)
	if !tt.HasText("sczmlp") || !tt.HasText("获取补丁") || !tt.HasText(trainerCode) || tt.HasText("游戏汉化补丁") {
		t.Fatal(tt.Texts())
	}
	a.loaderFilter.Set(frameworkName(zhID))
	a.local.Components[zhID] = component{"游戏汉化补丁", adoptedSource, "v0.5.0"}
	it := a.items[zhID]
	it.Latest = candidate{Version: "v0.5.4"}
	a.items[zhID] = it
	a.filter.Set("可更新")
	a.invalidate()
	tt.Frame()
	if !tt.HasText("Minidoracat") || !tt.HasText("v0.5.4") || !tt.HasText("可更新  1") || tt.HasText("单人训练器") {
		t.Fatal(tt.Texts())
	}
}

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
	must(t, tt.Click(frameworkName(trainerID)))
	if !tt.HasText("已停用") || tt.HasText("游戏汉化补丁") || !tt.HasText("单人训练器") || tt.HasText("多人扩容") {
		t.Fatal("standalone filter or status incorrect")
	}
	must(t, tt.Click(pages[1]))
	if !tt.HasText("avrt.dll") || !tt.HasText("hid.dll") {
		t.Fatal("missing independent loaders")
	}
	must(t, tt.Click(allLoaders))
	must(t, tt.Click(frameworkName(zhID)))
	if tt.HasText("单人训练器") || !tt.HasText("游戏汉化补丁") || tt.HasText("Defilade Framework Loader") {
		t.Fatal("loader page did not isolate hid.dll")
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
