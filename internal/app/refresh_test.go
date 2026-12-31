package app

import (
	"context"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestManagerCheckScopeAndReleaseChannel(t *testing.T) {
	old := version
	defer func() { version = old }()
	const tag = "v2.3.1"
	name := strings.ReplaceAll(platform.ManagerArchive, "{tag}", tag)
	hash := storage.Digest([]byte("manager"))
	for _, current := range []string{"v2.3.0", "v2.3.1-dev.12345678", tag} {
		t.Run(current, func(t *testing.T) {
			version = current
			a := newDesktop(defaultSettings())
			id := official[0].ID
			a.items[id] = item{Mod: official[0], Latest: candidate{Version: "v1.5.0"}}
			n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
				switch r.URL.String() {
				case releasesURL(project, 1):
					return 200, nil, fmt.Sprintf(`[{"tag_name":"%s","assets":[{"name":%q,"size":7,"browser_download_url":"https://github.com/%s/releases/download/%s/%s"},{"name":"SHA256SUMS.txt","browser_download_url":"https://github.com/%s/releases/download/%s/SHA256SUMS.txt"}]}]`, tag, name, project, tag, name, project, tag)
				case "https://github.com/" + project + "/releases/download/" + tag + "/SHA256SUMS.txt":
					return 200, nil, hash + "  " + name + "\n"
				default:
					t.Fatalf("manager check fetched unrelated resource: %s", r.URL)
					return 404, nil, ""
				}
			})
			apply, msg, err := a.managerJob(t.Context(), n)
			must(t, err)
			apply()
			if !strings.Contains(msg, tag) || a.update.Hash != hash || a.update.managerUpdate() != (current == "v2.3.0") || a.items[id].Latest.Version != "v1.5.0" {
				t.Fatalf("%s: %+v", msg, a.update)
			}
		})
	}
}

func TestManualModCheckLeavesManagerAlone(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "v2.3.0"
	a := newDesktop(defaultSettings())
	a.update = managerRelease(storage.Digest([]byte("existing")))
	var manager, releases atomic.Int32
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host == "raw.githubusercontent.com" {
			return 200, nil, string(resources.Baseline)
		}
		if r.URL.String() == releasesURL(project, 1) {
			manager.Add(1)
		} else {
			releases.Add(1)
		}
		return 200, nil, "[]"
	})
	apply, _, err := a.refreshJob(modsAndLoader)(t.Context(), n)
	must(t, err)
	apply()
	if manager.Load() != 0 || releases.Load() == 0 || !a.update.managerUpdate() {
		t.Fatalf("manual refresh changed manager: %d, %d, %v", manager.Load(), releases.Load(), a.update)
	}
	apply, _, err = a.refreshJob(startup)(t.Context(), n)
	must(t, err)
	apply()
	if manager.Load() != 1 || a.update.managerUpdate() {
		t.Fatal("stable startup failed to refresh the manager candidate")
	}
}

func TestSourceRefreshAndSingleModIsolation(t *testing.T) {
	endpoint := transport.Endpoint{Address: "https://mods.example/index.json"}
	endpoint.Consent = endpoint.ConsentKey()
	a := newDesktop(defaultSettings())
	id := official[0].ID
	a.items[id] = item{Mod: official[0], Latest: candidate{Version: "v1.2.0"}}
	var sourceCalls, repoCalls int
	tag := "v1.0.0"
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		switch r.URL.String() {
		case endpoint.Address:
			sourceCalls++
			return 200, nil, fmt.Sprintf(`{"schemaVersion":1,"name":"Pack","mods":[{"id":"alpha","name":"Alpha","framework":"DFL","url":"https://mods.example/alpha.zip","size":4,"version":%q,"sha256":%q}]}`, tag, storage.Digest([]byte(tag)))
		case releasesURL(official[0].Repo, 1):
			repoCalls++
			return 200, nil, strings.ReplaceAll(releaseList(official[0].Repo, "v1.3.0", false, "sha256:"+storage.Digest([]byte("zip"))), "Demo-", "DefiladeMultiPlayer-")
		default:
			t.Fatalf("unexpected request: %s", r.URL)
			return 404, nil, ""
		}
	})
	n.cfg.Sources = []transport.Endpoint{endpoint, {Address: "https://untrusted.example/"}}
	run := func(j job) { t.Helper(); apply, _, err := j(t.Context(), n); must(t, err); apply() }
	run(a.refreshJob(sourcesOnly))
	run(a.refreshJob(communityOnly))
	if sourceCalls != 1 || repoCalls != 0 || a.items[id].Latest.Version != "v1.2.0" || a.items["alpha"].Latest.Version != tag {
		t.Fatal("source refresh mixed in release requests or dropped known versions")
	}
	tag = "v1.1.0"
	run(a.modJob(a.items["alpha"]))
	run(a.refreshJob(communityOnly))
	if sourceCalls != 2 || repoCalls != 0 || a.items["alpha"].Latest.Version != tag {
		t.Fatal("static check lost the refreshed target manifest")
	}
	it := a.items[id]
	it.Err = "previous timeout"
	run(a.modJob(it))
	if sourceCalls != 2 || repoCalls != 1 || a.items[id].Latest.Version != "v1.3.0" || a.items[id].Err != "" || a.items["alpha"].Latest.Version != tag {
		t.Fatal("single check failed to isolate and retry the requested mod")
	}
	n.cfg.Sources[0].Disabled = true
	if _, err := n.checkOne(t.Context(), a.items["alpha"]); err == nil || sourceCalls != 2 {
		t.Fatal("queried a disabled source")
	}
	it.Conflict = true
	if _, err := n.checkOne(t.Context(), it); err == nil || repoCalls != 1 {
		t.Fatal("retried a conflicting source")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if apply, _, err := a.refreshJob(sourcesOnly)(ctx, n); apply != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled refresh replaced the previous catalog")
	}
}
