package app

import (
	"archive/zip"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if root := os.Getenv("DFM_HANDOFF_TEST_DIR"); root != "" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "--test-prepare", "--test-no-ack", updateHelper, updateRestart:
			platform.DataDir = root
			testManagerProcess()
			return
		}
	}
	dir, err := os.MkdirTemp("", "dfm-tests-")
	if err != nil {
		panic(err)
	}
	platform.DataDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestPortableData(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	platform.DataDir = t.TempDir()
	root, p := fixture(t)
	other, q := fixture(t)
	const old = ".DefiladeManager/"
	writeFile(t, root, old+stateFile, "dev state")
	writeFile(t, root, old+journalFile, "dev journal")
	writeFile(t, root, old+blobs+"mine", "dev backup")
	s := applyPlan(t, p)
	applyPlan(t, q)
	if gameStore(root) == gameStore(other) || (gameStore(root) == gameStore(strings.ToUpper(root))) != (runtime.GOOS == "windows") {
		t.Fatal("game path isolation")
	}
	expect(t, gameStore(root), blobs+s.Files[platform.DLL].Original, "original")
	if _, e := os.Stat(filepath.Join(other, ".DefiladeManager")); !os.IsNotExist(e) {
		t.Fatal("created game-local data")
	}
	cfg := defaultSettings()
	cfg.Game = root
	cfg.Password, cfg.Token = "not-exported", "not-exported"
	cfg.Theme = "深色"
	archive := filepath.Join(t.TempDir(), "data.zip")
	writeFile(t, gameStore(root), journalFile, "pending")
	if exportData(t.Context(), archive, cfg) == nil {
		t.Fatal("exported interrupted state")
	}
	must(t, os.Remove(filepath.Join(gameStore(root), journalFile)))
	must(t, exportData(t.Context(), archive, cfg))
	z, e := zip.OpenReader(archive)
	must(t, e)
	for _, f := range z.File {
		r, e := f.Open()
		must(t, e)
		b, e := io.ReadAll(r)
		r.Close()
		must(t, e)
		if strings.Contains(string(b), cfg.Password) {
			t.Fatal("exported credential")
		}
	}
	z.Close()
	platform.DataDir = t.TempDir()
	moved := filepath.Join(t.TempDir(), "新位置")
	must(t, os.Rename(root, moved))
	locate := func(prev string) (string, error) {
		if prev != root {
			t.Fatal(prev)
		}
		return moved, nil
	}
	writeFile(t, other, "dfl/core.gd", "incompatible")
	if _, e = importData(t.Context(), archive, defaultSettings(), locate); e == nil {
		t.Fatal("accepted changed game files")
	}
	for _, path := range []string{gameStore(moved), gameStore(other), configFile()} {
		if _, e = os.Stat(path); !os.IsNotExist(e) {
			t.Fatal("partial import", path)
		}
	}
	writeFile(t, other, "dfl/core.gd", "core")
	existing := defaultSettings()
	existing.Token = "local"
	got, e := importData(t.Context(), archive, existing, locate)
	must(t, e)
	if got.Game != moved || got.Theme != cfg.Theme || got.Password != "" || got.Token != existing.Token {
		t.Fatal("incorrect preferences")
	}
	for _, path := range []string{moved, other} {
		restored, e := readState(path)
		must(t, e)
		must(t, integrity(restored))
	}
	prior, e := readState(moved)
	must(t, e)
	prior.Generation++
	must(t, storage.SaveJSON(filepath.Join(gameStore(moved), stateFile), prior))
	if _, e = importData(t.Context(), archive, got, locate); e == nil {
		t.Fatal("overwrote conflicting state")
	}
	cleanPlan := newPlan(prior)
	must(t, cleanPlan.drop([]string{kinds.DFL}, true))
	applyPlan(t, cleanPlan)
	expect(t, moved, platform.DLL, "original")
	expect(t, moved, old+stateFile, "dev state")
	expect(t, moved, old+journalFile, "dev journal")
	expect(t, moved, old+blobs+"mine", "dev backup")
	expect(t, other, platform.DLL, "loader")
}

func TestSelectedModUpdatesInstalledDFL(t *testing.T) {
	before := platform.DataDir
	defer func() { platform.DataDir = before }()
	platform.DataDir = t.TempDir()
	root, p := fixture(t)
	m := official[0]
	id := m.ID
	writeFile(t, root, "dfl/user.gd", "personal")
	must(t, p.put(id, component{m.Name, m.Source, "v1.0.0"}, map[string][]byte{teamsConfig: []byte("defaults"), "dfl/plugins/" + id + "/main.gd": []byte("script")}, false))
	s := applyPlan(t, p)
	writeFile(t, root, teamsConfig, "changed")
	d := loader{API: 2, Revision: 2, Files: map[string]string{}}
	for name, b := range map[string]string{platform.DLL: "loader", "dfl/core.gd": "upgraded", "dfl/matching.gd": "added", "dfl/games.json": "{}"} {
		h := storage.Digest([]byte(b))
		d.Files[name] = h
		writeFile(t, platform.DataDir, "cache/"+h, b)
	}
	n, e := connect(defaultSettings(), func(string, float64) {})
	must(t, e)
	defer n.client.CloseIdleConnections()
	rows := map[string]item{id: {Mod: m, Latest: candidate{Version: "v1.0.0", URL: "https://example.com/mod.zip"}}}
	plan, e := n.build(t.Context(), s, install, []string{id}, rows, d, false)
	must(t, e)
	if !strings.Contains(plan.summary(), "DFL r2") {
		t.Fatal("missing loader in confirmation")
	}
	s = applyPlan(t, plan)
	must(t, integrity(s))
	expect(t, root, "dfl/core.gd", "upgraded")
	expect(t, root, "dfl/matching.gd", "added")
	expect(t, root, teamsConfig, "changed")
	plan, e = n.build(t.Context(), s, clean, nil, nil, d, true)
	must(t, e)
	applyPlan(t, plan)
	expect(t, root, platform.DLL, "original")
	expect(t, root, "dfl/user.gd", "personal")
}
