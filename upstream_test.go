package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSteamReplacement(t *testing.T) {
	root, p := fixture(t)
	s := applyPlan(t, p)
	writeFile(t, root, dll, "replacement")
	d := loader{Revision: 2, API: 2, Originals: []string{digest([]byte("replacement"))}, Files: map[string]string{dll: digest([]byte("loader"))}}
	files := map[string][]byte{dll: []byte("loader"), marker: {}, "dfl/core.gd": []byte("new")}
	if newPlan(s).loader(d, files, false) == nil {
		t.Fatal("silently overwrote new Steam DLL")
	}
	q := newPlan(s)
	must(t, q.loader(d, files, true))
	s = applyPlan(t, q)
	expect(t, root, backupDLL, "replacement")
	r := newPlan(s)
	must(t, r.drop([]string{coreID}, true))
	applyPlan(t, r)
	expect(t, root, dll, "replacement")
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
	target, _ := url.Parse("https://api.github.com")
	p, e := proxyRule(target, "http=proxy:80;https=proxy:443", "localhost")
	must(t, e)
	if p.Host != "proxy:443" {
		t.Fatal(p)
	}
	p, e = proxyRule(target, "proxy:80", "*.github.com")
	must(t, e)
	if p != nil {
		t.Fatal(p)
	}
	for _, proto := range []string{"http", "https", "socks5", "socks5h"} {
		cfg := settings{Mode: custom, Proxy: proto + "://localhost:7890", User: "tester", Password: "example-secret"}
		b, e := json.Marshal(cfg)
		must(t, e)
		if strings.Contains(string(b), cfg.Password) {
			t.Fatal("credential in configuration")
		}
		client, e := httpClient(cfg)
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
	originalDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = originalDir }()
	n, e := connect(settings{Mode: direct, Strategy: only}, func(label string, _ float64) { t.Log(label) })
	must(t, e)
	defer n.client.CloseIdleConnections()
	d, e := parseLoader(baseline)
	must(t, e)
	d.Originals = append(d.Originals, digest([]byte("stock")))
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
		writeFile(t, root, dll, "stock")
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
		p, e = n.build(ctx, s, repair, []string{coreID}, items, d, false)
		must(t, e)
		if len(p.changes) != 0 {
			t.Fatal("unexpected changes on repair")
		}
		p, e = n.build(ctx, s, clean, nil, nil, d, true)
		must(t, e)
		applyPlan(t, p)
		expect(t, root, dll, "stock")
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
			if name != dll && name != report && !strings.HasPrefix(name, "dfl/") {
				continue
			}
			writeFile(t, root, name, string(b))
			if strings.HasPrefix(name, "dfl/") && strings.Count(name, "/") == 1 {
				added = append(added, fmt.Sprintf("%s %s", digest(b), strings.TrimPrefix(name, "dfl/")))
			}
		}
		writeFile(t, root, backupDLL, "stock")
		writeFile(t, root, dir+dll, "stock")
		writeFile(t, root, legacy+"/versions.txt", tag+"\n")
		writeFile(t, root, dir+"mods.txt", string(files["mods.txt"]))
		writeFile(t, root, dir+"existing.txt", "")
		writeFile(t, root, dir+"added.txt", strings.Join(added, "\n"))
		writeFile(t, root, dir+"report.txt", "-")
		writeFile(t, root, legacy+"/report-installed.txt", digest(files[report]))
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
		writeFile(t, root, dir+dll, "bad")
		if _, e = n.migration(ctx, empty(root), d); e == nil {
			t.Fatal("accepted corrupt original")
		}
		expect(t, root, legacy+"/versions.txt", tag+"\n")
		writeFile(t, root, dir+dll, "stock")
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
		expect(t, root, dll, "stock")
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
	must(t, q.put(coreID, component{"DFL", "官方", "r2"}, map[string][]byte{dll: []byte("new loader"), backupDLL: []byte("original"), marker: {}, "dfl/core.gd": []byte("new core")}, false))
	q.next.Revision = 2
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := q.commit(ctx, func(p string, _ float64) {
		if p == dll {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("uncanceled")
	}
	expect(t, root, "dfl/core.gd", "core")
	expect(t, root, dll, "loader")
	must(t, integrity(s))
}
