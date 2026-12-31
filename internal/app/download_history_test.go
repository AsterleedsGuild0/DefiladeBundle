package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
)

func TestDownloadHistoryFailedJob(t *testing.T) {
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host == "github.com" {
			return 503, nil, "private server error"
		}
		return 200, nil, "bad"
	})
	n.cfg.Strategy = transport.First
	n.cfg.Mirrors = []transport.Endpoint{{Name: "mirror", Address: "https://mirror.invalid/", Release: true}}
	previous := transport.Measurement{At: time.Now().Add(-time.Hour), Bytes: 123, MS: 200}
	n.cfg.Downloads = map[string]transport.Measurement{"mirror": previous}
	n.cfg.History = map[string][]transport.Measurement{"mirror": {previous}}
	a := newDesktop(n.cfg)
	asset := candidate{URL: observationURL, Size: 3, Hash: storage.Digest([]byte("abc"))}
	if _, err := n.download(t.Context(), asset, "release"); !errors.Is(err, badHash) {
		t.Fatalf("expected failed fallback, got %v", err)
	}
	a.mergeDownloads(n.takeDownloads())
	var saved transport.Settings
	must(t, storage.LoadJSON(configFile(), &saved))
	if len(saved.Downloads) != 1 || saved.Downloads["mirror"].Bytes != previous.Bytes || len(saved.History["mirror"]) != 2 || len(saved.History[transport.Only]) != 1 {
		t.Fatalf("failed job lost feedback or replaced verified download: %+v, %+v", saved.Downloads, saved.History)
	}
	for route, history := range saved.History {
		m := history[len(history)-1]
		if m.At.IsZero() || m != (transport.Measurement{At: m.At, Err: "下载失败"}) {
			t.Fatalf("%s stored raw errors or unverified data: %+v", route, m)
		}
	}
}

func TestDownloadHistoryLocalErrorsAndMetadata(t *testing.T) {
	n := fakeNetwork(t, "", func(*http.Request) (int, http.Header, string) { return 200, nil, "abc" })
	_, err := n.metadata(t.Context(), observationURL)
	must(t, err)
	asset := candidate{URL: observationURL, Size: 3, Hash: storage.Digest([]byte("abc"))}
	// Refuse publication after a fully verified transfer, not merely before I/O.
	dst := filepath.Join(platform.DataDir, "cache", asset.Hash)
	must(t, os.MkdirAll(dst, 0700))
	if _, err := n.download(t.Context(), asset, "release"); err == nil {
		t.Fatal("publishing over a directory unexpectedly succeeded")
	}
	if got := n.takeDownloads(); len(got) != 0 {
		t.Fatalf("metadata or local errors affected route history: %+v", got)
	}
}

func TestDownloadHistoryRateAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := transport.Measurement{At: now.Add(-24 * time.Hour), Bytes: 1 << 20, MS: 1}
	c := transport.Settings{History: map[string][]transport.Measurement{
		"expired": {old},
		"mirror": {
			old,
			{At: now.Add(-time.Hour), Bytes: 300, MS: 500},
			{At: now, Bytes: 900, ElapsedNS: int64(1500 * time.Millisecond), MS: 1},
			{At: now, Err: "下载失败", Bytes: 1000, MS: 10},
			{At: now.Add(time.Minute), Bytes: 5000, MS: 1},
		},
	}}
	if good, total, speed := downloadStats(c, "mirror", now); good != 2 || total != 3 || speed != 600 {
		t.Fatalf("stats = %d/%d at %d B/s", good, total, speed)
	}
	if good, total, speed := downloadStats(c, "expired", now); good != 0 || total != 0 || speed != 0 {
		t.Fatalf("expired stats = %d/%d at %d B/s", good, total, speed)
	}
	fresh := recentDownloadHistory(c.History, now)
	if len(fresh) != 1 || len(fresh["mirror"]) != 3 || len(c.History["mirror"]) != 5 || c.History["mirror"][0] != old {
		t.Fatalf("pruning retained expired attempts or changed the source: %+v, %+v", c.History, fresh)
	}
}

func TestDownloadHistoryBoundedConcurrent(t *testing.T) {
	n := fakeNetwork(t, "", nil)
	previous := make([]transport.Measurement, 1, 2)
	previous[0] = transport.Measurement{At: time.Now(), Bytes: 999, MS: 10}
	n.cfg.History = map[string][]transport.Measurement{transport.Only: previous}
	n.cfg.Strategy = transport.Automatic
	n.cfg.Mirrors = []transport.Endpoint{{Name: "mirror", Address: "https://mirror.invalid/", Release: true}}
	a := newDesktop(n.cfg)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			n.recordDownload(transport.Only, transport.Measurement{Bytes: int64(i + 1), MS: 10})
			n.routes(observationURL, "release")
		})
	}
	wg.Wait()
	// The last verified download must survive even after it leaves the window.
	for range 12 {
		n.recordDownload(transport.Only, transport.Measurement{Err: "下载失败"})
	}
	a.mergeDownloads(n.takeDownloads())
	if latest := a.cfg.Downloads[transport.Only]; latest.Bytes < 1 || latest.Bytes > 20 {
		t.Fatalf("lost the last verified transfer: %+v", latest)
	}
	if good, total, speed := downloadStats(a.cfg, transport.Only, time.Now()); good != 0 || total != 12 || speed != 0 {
		t.Fatalf("window = %d/%d at %d B/s", good, total, speed)
	}
	if previous[:2][1] != (transport.Measurement{}) || len(n.cfg.History[transport.Only]) != 1 || len(n.cfg.Downloads) != 0 {
		t.Fatal("worker or merge mutated the original settings")
	}
}

func TestDownloadHistoryAutomaticRanking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		fast := transport.Measurement{At: now, Bytes: 1 << 20, MS: 1000}
		slower := transport.Measurement{At: now, Bytes: 768 << 10, MS: 1000}
		old := fast
		old.At = now.Add(-20 * time.Hour)
		expired := fast
		expired.At = now.Add(-24 * time.Hour)
		failed := transport.Measurement{At: now, Err: "下载失败"}
		tiny := transport.Measurement{At: now, Bytes: 1024, MS: 1}
		mirror := transport.Endpoint{Name: "mirror", Address: "https://mirror.invalid/", Raw: true, Release: true}
		c := transport.Settings{
			Mode: transport.Custom, Strategy: transport.Automatic, Mirrors: []transport.Endpoint{mirror},
			Timings: map[string]transport.Measurement{
				transport.Only + "/release": {MS: 50}, "mirror/release": {MS: 5},
				transport.Only + "/raw": {MS: 50}, "mirror/raw": {MS: 5},
			},
			Deep: map[string]transport.Measurement{transport.Only: fast},
		}
		for _, tc := range []struct {
			name             string
			official, mirror []transport.Measurement
			want             string
		}{
			{"quick only", nil, nil, "mirror"},
			{"faster official", []transport.Measurement{fast}, []transport.Measurement{slower}, transport.Only},
			{"success ratio", []transport.Measurement{slower}, []transport.Measurement{fast, failed}, transport.Only},
			{"recency", []transport.Measurement{slower}, []transport.Measurement{old}, transport.Only},
			{"stale", []transport.Measurement{expired}, nil, "mirror"},
			{"too small", []transport.Measurement{tiny}, nil, "mirror"},
			{"one failure", nil, []transport.Measurement{failed}, "mirror"},
			{"repeated failures", nil, []transport.Measurement{failed, failed}, transport.Only},
			{"unreliable", nil, []transport.Measurement{fast, failed, failed}, transport.Only},
			{"equal results", []transport.Measurement{fast}, []transport.Measurement{fast}, "mirror"},
		} {
			c.History = map[string][]transport.Measurement{transport.Only: tc.official, mirror.Name: tc.mirror, transport.OfficialDirect: {fast}}
			n := network{cfg: c}
			if list := n.routes(observationURL, "release"); len(list) != 2 || list[0].Name != tc.want {
				t.Errorf("%s: got %+v, want %s first", tc.name, list, tc.want)
			}
		}
		c.History = nil
		n := network{cfg: c}
		n.recordDownload(transport.Only, fast)
		if list := n.routes(observationURL, "release"); list[0].Name != transport.Only {
			t.Fatalf("ignored an earlier transfer in the same job: %+v", list)
		}
		if list := n.routes("https://raw.githubusercontent.com/o/r/file", "raw"); list[0].Name != mirror.Name {
			t.Fatalf("release history affected Raw: %+v", list)
		}
		n.cfg.Strategy = mirror.Name
		if list := n.routes(observationURL, "release"); list[0].Name != mirror.Name {
			t.Fatalf("overrode manual route: %+v", list)
		}
		n.recordDownload(mirror.Name, transport.Measurement{Bytes: 2 << 20, MS: 1000})
		n.cfg.Strategy = transport.First
		if list := n.routes(observationURL, "release"); list[0].Name != transport.Only {
			t.Fatalf("overrode official-first: %+v", list)
		}
		n.cfg.Strategy = transport.Automatic
		n.blocked = map[string]bool{mirror.Address: true}
		if list := n.routes(observationURL, "release"); len(list) != 1 || list[0].Name != transport.Only {
			t.Fatalf("included blocked mirror: %+v", list)
		}
	})
}
