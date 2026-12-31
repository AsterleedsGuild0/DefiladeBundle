package app

import (
	"context"
	"encoding/json"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSteamReplacement(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	writeFile(t, root, platform.DLL, "replacement")
	d := loader{Revision: 2, API: 2, Originals: []string{storage.Digest([]byte("replacement"))}, Files: map[string]string{platform.DLL: storage.Digest([]byte("loader"))}}
	files := map[string][]byte{platform.DLL: []byte("loader"), marker: {}, "dfl/core.gd": []byte("new")}
	if newPlan(s).loader(d, files, false) == nil {
		t.Fatal("silently overwrote new Steam DLL")
	}
	q := newPlan(s)
	must(t, q.loader(d, files, true))
	s = applyPlan(t, q)
	expect(t, root, backupDLL, "replacement")
	r := newPlan(s)
	must(t, r.drop([]string{kinds.DFL}, true))
	applyPlan(t, r)
	expect(t, root, platform.DLL, "replacement")
}

func TestSourcesAndProxy(t *testing.T) {
	n := network{}
	root := t.TempDir()
	file := filepath.Join(root, "源.json")
	for _, id := range []string{"community", "battle_reports", "con", "../unsafe"} {
		writeFile(t, root, "源.json", fmt.Sprintf(`{"schemaVersion":1,"name":"社区","mods":[{"id":%q,"name":"测试","provider":"github","repo":"example/mod","archive":"Example-{tag}.zip","dflApi":2}]}`, id))
		src, e := n.source(t.Context(), file)
		if id == "community" {
			must(t, e)
			if src.Mods[0].Source == "" {
				t.Fatal("missing source identity")
			}
		} else if e == nil {
			t.Fatal(id)
		}
	}
	for _, proto := range []string{"http", "https", "socks5", "socks5h"} {
		cfg := transport.Settings{Mode: transport.Custom, Proxy: proto + "://localhost:7890", User: "tester", Password: "example-secret"}
		b, e := json.Marshal(cfg)
		must(t, e)
		if strings.Contains(string(b), cfg.Password) {
			t.Fatal("credential in configuration")
		}
		client, e := transport.HTTPClient(cfg)
		must(t, e)
		client.CloseIdleConnections()
	}
}

// Download only: no plugin, DLL or old installer is executed. The simulated
// original is trusted only by the test's in-memory copy of the manifest.
func TestGitHubPackages(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("requires GitHub Actions")
	}
	originalDir := platform.DataDir
	platform.DataDir = t.TempDir()
	defer func() { platform.DataDir = originalDir }()
	n, e := connect(transport.Settings{Mode: transport.Direct, Strategy: transport.Only}, func(label string, _ float64) { t.Log(label) })
	must(t, e)
	defer n.client.CloseIdleConnections()
	d, e := parseLoader(resources.Baseline)
	must(t, e)
	d.Originals = append(d.Originals, storage.Digest([]byte("stock")))
	ctx := t.Context()
	items := map[string]item{}
	var ids []string
	for _, m := range official {
		a, e := n.latest(ctx, m)
		must(t, e)
		t.Log(m.ID, a.Version)
		items[m.ID] = item{Mod: m, Latest: a}
		ids = append(ids, m.ID)
	}
	game := func(t *testing.T) string {
		root := t.TempDir()
		writeFile(t, root, "Defilade.exe", "test")
		writeFile(t, root, platform.DLL, "stock")
		writeFile(t, root, "other.dll", "external")
		return root
	}
	t.Run("InstallSelection", func(t *testing.T) {
		root := game(t)
		p, e := n.build(ctx, empty(root), install, ids[:2], items, d, false)
		must(t, e)
		s := applyPlan(t, p)
		must(t, integrity(s))
		if _, ok := s.Components[ids[2]]; ok {
			t.Fatal("installed unchecked plugin")
		}
		expect(t, root, marker, "")
		writeFile(t, root, teamsConfig, "changed")
		p, e = n.build(ctx, s, install, ids, items, d, false)
		must(t, e)
		s = applyPlan(t, p)
		expect(t, root, teamsConfig, "changed")
		must(t, integrity(s))
		p, e = n.build(ctx, s, repair, []string{kinds.DFL}, items, d, false)
		must(t, e)
		if len(p.changes) != 0 {
			t.Fatal("unexpected changes on repair")
		}
		p, e = n.build(ctx, s, clean, nil, nil, d, true)
		must(t, e)
		applyPlan(t, p)
		expect(t, root, platform.DLL, "stock")
		expect(t, root, "other.dll", "external")
	})
	t.Run("MigrateAndUpgrade", func(t *testing.T) {
		root := game(t)
		tag := "v1.0.5"
		files, e := n.historic(ctx, tag)
		must(t, e)
		dir := legacy + "/" + tag + "/"
		var added []string
		for name, b := range files {
			if name != platform.DLL && name != report && !strings.HasPrefix(name, "dfl/") {
				continue
			}
			writeFile(t, root, name, string(b))
			if strings.HasPrefix(name, "dfl/") && strings.Count(name, "/") == 1 {
				added = append(added, fmt.Sprintf("%s %s", storage.Digest(b), strings.TrimPrefix(name, "dfl/")))
			}
		}
		writeFile(t, root, backupDLL, "stock")
		writeFile(t, root, dir+platform.DLL, "stock")
		writeFile(t, root, legacy+"/versions.txt", tag+"\n")
		writeFile(t, root, dir+"mods.txt", string(files["mods.txt"]))
		writeFile(t, root, dir+"existing.txt", "")
		writeFile(t, root, dir+"added.txt", strings.Join(added, "\n"))
		writeFile(t, root, dir+"report.txt", "-")
		writeFile(t, root, legacy+"/report-installed.txt", storage.Digest(files[report]))
		for i, v := range []string{"v1.3.0", "v0.4.0"} {
			m := official[i]
			f, e := n.exactRelease(ctx, m, v)
			must(t, e)
			payload, e := extract(f, m, v)
			must(t, e)
			must(t, os.RemoveAll(filepath.Join(root, "dfl/plugins", m.ID)))
			for name, b := range payload {
				if name != teamsConfig {
					writeFile(t, root, name, string(b))
				}
			}
		}
		writeFile(t, root, teamsConfig, "custom")
		writeFile(t, root, legacy+"/notes.txt", "mine")
		writeFile(t, root, "mods/zombie_mode/plugin.json", "foreign")
		writeFile(t, root, "libsentry_orig.dll", "foreign")
		writeFile(t, root, dir+platform.DLL, "bad")
		if _, e = n.migration(ctx, empty(root), d); e == nil {
			t.Fatal("accepted corrupt original")
		}
		expect(t, root, legacy+"/versions.txt", tag+"\n")
		writeFile(t, root, dir+platform.DLL, "stock")
		p, e := n.build(ctx, empty(root), migrate, nil, nil, d, false)
		must(t, e)
		s := applyPlan(t, p)
		if hasLegacy(root) || s.Components["dynamic_teams"].Version != "v1.3.0" || s.Components["defilade_optimizer"].Version != "v0.4.0" || !inspectBackup(s, d).Ready {
			t.Fatal("incomplete takeover", inspectBackup(s, d))
		}
		if _, err := os.Stat(filepath.Join(root, dir)); !os.IsNotExist(err) {
			t.Fatal("obsolete backup retained")
		}
		expect(t, root, legacy+"/notes.txt", "mine")
		expect(t, root, teamsConfig, "custom")
		must(t, integrity(s))
		p, e = n.build(ctx, s, install, ids, items, d, false)
		must(t, e)
		s = applyPlan(t, p)
		for _, id := range ids {
			if s.Components[id].Version != items[id].Latest.Version {
				t.Fatal("upgrade failed", id)
			}
		}
		p, e = n.build(ctx, s, clean, nil, nil, d, true)
		must(t, e)
		applyPlan(t, p)
		expect(t, root, platform.DLL, "stock")
		expect(t, root, "other.dll", "external")
		expect(t, root, "mods/zombie_mode/plugin.json", "foreign")
		expect(t, root, "libsentry_orig.dll", "foreign")
		if _, e = os.Stat(filepath.Join(root, "dfl")); !os.IsNotExist(e) {
			t.Fatal("DFL directory not cleaned")
		}
	})
}
func TestMidUpdateRollback(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	q := newPlan(s)
	must(t, q.put(kinds.DFL, component{"DFL", "官方", "r2"}, map[string][]byte{platform.DLL: []byte("new loader"), backupDLL: []byte("original"), marker: {}, "dfl/core.gd": []byte("new core")}, false))
	q.next.Revision = 2
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := q.commit(ctx, func(p string, _ float64) {
		if p == platform.DLL {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("uncanceled")
	}
	expect(t, root, "dfl/core.gd", "core")
	expect(t, root, platform.DLL, "loader")
	must(t, integrity(s))
}
