package app

import (
	"encoding/base64"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSourceConsent(t *testing.T) {
	e := transport.Endpoint{Address: "https://example.com/mods.json"}
	if e.Trusted() {
		t.Fatal("legacy source was trusted")
	}
	a := newDesktop(transport.Settings{Sources: []transport.Endpoint{e}})
	tt := ui.NewTester(a.view, 1080, 750)
	must(t, tt.Click(widgets.Pages[3]))
	if !tt.HasText("待确认风险") || !tt.HasText(community) || !tt.HasText("启用") {
		t.Fatal("missing trust controls")
	}
	e.Consent = e.ConsentKey()
	e.Name = "alias"
	original := []transport.Endpoint{e}
	portable := portableSources(original)
	if !original[0].Trusted() || portable[0].Trusted() || portable[0].Consent != "" || !portable[0].Disabled {
		t.Fatal("consent transfer")
	}
	e.Address += "?different"
	if e.Trusted() {
		t.Fatal("consent followed address change")
	}
}

func TestSignedRegistry(t *testing.T) {
	dir := os.Getenv("REGISTRY_FIXTURE")
	if dir == "" {
		t.Skip("run test_r2 with MANAGER_REPO")
	}
	oldRoot, oldURL, oldPackages, oldData := registryRootB64, registryURL, packagesURL, platform.DataDir
	defer func() {
		registryRootB64, registryURL, packagesURL, platform.DataDir = oldRoot, oldURL, oldPackages, oldData
	}()
	platform.DataDir = t.TempDir()
	anchor, e := os.ReadFile(filepath.Join(dir, "root.json"))
	must(t, e)
	registryRootB64 = base64.StdEncoding.EncodeToString(anchor)
	var currentVersion, requests atomic.Int32
	currentVersion.Store(1)
	files := http.FileServer(http.Dir(dir))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/meta/metadata/timestamp.json" {
			r.URL.Path = fmt.Sprintf("/stamp%d", currentVersion.Load())
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	registryURL = server.URL + "/meta"
	packagesURL = server.URL + "/packages"
	n := &network{client: server.Client(), progress: func(string, float64) {}, blocked: map[string]bool{}}
	ctx := t.Context()
	d, e := n.registry(ctx, true)
	must(t, e)
	rows, e := d.rows()
	must(t, e)
	count := requests.Load()
	_, e = n.registry(ctx, true)
	must(t, e)
	if requests.Load() != count+1 {
		t.Fatal("unchanged revision fetched catalog")
	}
	root, initial := fixture(t)
	s := doAction(t, applyPlan(t, initial), localImport, seFixture(t, "1.3.2"))
	ids := []string{"demo", "se:SE.demo"}
	apply := func() {
		p, e := n.build(ctx, s, install, ids, rows, loader{API: 2}, false)
		must(t, e)
		must(t, n.checkRevision(ctx, p.catalogRevision))
		s = applyPlan(t, p)
	}
	apply()
	expect(t, root, "dfl/plugins/demo/main.gd", "extends Node")
	expect(t, root, "mods/SE.demo/demo.pck", "fixture")
	currentVersion.Store(2)
	if n.checkRevision(ctx, 1) == nil {
		t.Fatal("changed during preview")
	}
	d, e = n.registry(ctx, true)
	must(t, e)
	rows, e = d.rows()
	must(t, e)
	for _, id := range ids {
		if !rows[id].upgrade(s.Components[id], s.Details[id]) {
			t.Fatal(id, "missing upgrade")
		}
	}
	apply()
	expect(t, root, "dfl/plugins/demo/main.gd", "extends Node\n# revision 2")
	if s.Details["demo"].Registry.Sequence != 2 || s.Components[ids[1]].Version != "v1.3.0" {
		t.Fatal("update state")
	}
	currentVersion.Store(1)
	if old, e := n.registry(ctx, true); e == nil || old.Revision != 2 {
		t.Fatal("rollback accepted")
	}
	currentVersion.Store(3)
	_, e = n.registry(ctx, true)
	must(t, e)
	if _, e = n.download(ctx, rows["demo"].Latest, "release"); e == nil {
		t.Fatal("revoked cached ZIP")
	}
	n.cfg.RegistryDisabled = true
	if n.checkRevision(ctx, 3) == nil {
		t.Fatal("disabled registry installed")
	}
	s = doAction(t, s, uninstall, ids...)
	if s.Components["demo"].Version != "" || s.Details[ids[1]].Registry != nil {
		t.Fatal("uninstall left binding")
	}
}
