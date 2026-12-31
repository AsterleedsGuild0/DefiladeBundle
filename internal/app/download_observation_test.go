package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
)

const observationURL = "https://github.com/example/project/releases/download/v1.0.0/asset.zip"

func TestDownloadObservationRelease(t *testing.T) {
	n := fakeNetwork(t, "", nil)
	n.client.Transport = delayedAsset("progress")
	n.cfg.Timings = map[string]transport.Measurement{transport.Only + "/release": {MS: 17}}
	n.cfg.Downloads = map[string]transport.Measurement{transport.Only: {Bytes: 20}, "mirror": {Bytes: 30}}
	a := newDesktop(n.cfg)
	asset := candidate{URL: observationURL, Size: 3, Hash: storage.Digest([]byte("abc"))}
	synctest.Test(t, func(t *testing.T) {
		_, err := n.download(t.Context(), asset, "release")
		must(t, err)
		if a.cfg.Downloads[transport.Only].Bytes != 20 || len(a.cfg.History) != 0 {
			t.Fatal("worker mutated live history")
		}
		if _, err := os.Stat(configFile()); !os.IsNotExist(err) {
			t.Fatal("worker wrote settings")
		}
		a.cfg.Game = "changed during job"
		a.mergeDownloads(n.takeDownloads())
	})
	var saved transport.Settings
	must(t, storage.LoadJSON(configFile(), &saved))
	m := saved.Downloads[transport.Only]
	if m.At.IsZero() || m.Bytes != 3 || m.MS != 3200 || m.ElapsedNS != int64(3200*time.Millisecond) || m.Phases.BodyBytes != 2 || m.Phases.BodyNS != int64(1200*time.Millisecond) {
		t.Fatalf("redirect and first read must count only toward total time: %+v", m)
	}
	if history := saved.History[transport.Only]; len(history) != 1 || history[0] != m {
		t.Fatalf("missing verified release history: %+v", history)
	}
	if saved.Game != "changed during job" || saved.Timings[transport.Only+"/release"].MS != 17 || saved.Downloads["mirror"].Bytes != 30 || n.cfg.Downloads[transport.Only].Bytes != 20 {
		t.Fatal("merge replaced current settings, ranking, another route or the job's snapshot")
	}
	n.client.Transport = fakeServer(func(*http.Request) (int, http.Header, string) {
		t.Fatal("cache hit requested the asset again")
		return 0, nil, ""
	})
	_, err := n.download(t.Context(), asset, "release")
	must(t, err)
	if len(n.takeDownloads()) != 0 {
		t.Fatal("cache hit created a download sample")
	}
}

func TestDownloadObservationResumeAndFallback(t *testing.T) {
	const mirror = "https://mirror.invalid/"
	asset := candidate{URL: observationURL, Size: 6, Hash: storage.Digest([]byte("abcdef"))}
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host == "github.com" {
			return 200, nil, "wxyz"
		}
		if r.Header.Get("Range") == "bytes=3-" && r.Header.Get("If-Range") == `"v1"` {
			return 206, http.Header{"Etag": {`"v1"`}, "Content-Range": {"bytes 3-5/6"}}, "def"
		}
		return 200, nil, "fail"
	})
	n.cfg.Strategy = "mirror"
	n.cfg.Mirrors = []transport.Endpoint{{Name: "mirror", Address: mirror, Release: true}}
	part := filepath.Join(platform.DataDir, "cache", asset.Hash+"."+storage.Digest([]byte(mirror + asset.URL))[:12]+".part")
	must(t, os.MkdirAll(filepath.Dir(part), 0700))
	must(t, os.WriteFile(part, []byte("abc"), 0600))
	must(t, os.WriteFile(part+".etag", []byte(`"v1"`), 0600))
	_, err := n.download(t.Context(), asset, "release")
	must(t, err)
	asset = candidate{URL: observationURL + ".next", Size: 4, Hash: storage.Digest([]byte("wxyz"))}
	_, err = n.download(t.Context(), asset, "release")
	must(t, err)
	results := n.takeDownloads()
	if m := results["mirror"].latest; m.Bytes != 3 || m.Phases.BodyBytes != 0 || m.Phases.BodyNS != 0 || results[transport.Only].latest.Bytes != 4 {
		t.Fatalf("resume counted disk bytes or fallback used the wrong route: %+v", results)
	}
	if history := results["mirror"].history; len(history) != 2 || history[0].Bytes != 3 || history[1].Err != "下载失败" || history[1].Bytes != 0 {
		t.Fatalf("missing failed mirror attempt: %+v", history)
	}
}

type pacedRanges struct{ rangeOnly }
type pacedRangeBody struct{ io.ReadCloser }

func (r pacedRanges) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.rangeOnly.RoundTrip(req)
	if err == nil {
		resp.Body = pacedRangeBody{resp.Body}
	}
	return resp, err
}

func (b pacedRangeBody) Read(buf []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return b.ReadCloser.Read(buf[:min(len(buf), 32<<10)])
}

func TestDownloadObservationSegmented(t *testing.T) {
	data := strings.Repeat("a", int(2*rangeSize))
	asset := candidate{URL: observationURL, Size: int64(len(data)), Hash: storage.Digest([]byte(data))}
	n := fakeNetwork(t, "", nil)
	n.cfg.TimeoutSeconds = 1
	synctest.Test(t, func(t *testing.T) {
		n.client.Transport = pacedRanges{rangeOnly{func(req *http.Request) (int, http.Header, string) {
			time.Sleep(100 * time.Millisecond)
			var start, end int64
			_, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &start, &end)
			must(t, err)
			return 206, http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", start, end, asset.Size)}}, data[start : end+1]
		}}}
		_, err := n.download(t.Context(), asset, "release")
		must(t, err)
		row := n.takeDownloads()[transport.Only]
		m := row.latest
		if len(row.history) != 1 || row.history[0] != m {
			t.Fatalf("segmented retry counted as separate attempts: %+v", row.history)
		}
		if m.Bytes != asset.Size || m.MS < 1200 || m.Phases.BodyBytes != asset.Size-2*(32<<10) || m.Phases.BodyNS != int64(14*time.Millisecond) {
			t.Fatalf("range headers, EOF or first reads polluted body windows: %+v", m)
		}
	})
}

func TestDownloadObservationExclusions(t *testing.T) {
	for _, tc := range []struct {
		name, url, kind, body string
		want                  error
	}{
		{"external", "https://github.com.invalid/asset", "release", "abc", nil},
		{"raw", observationURL, "raw", "abc", nil},
		{"cancelled", observationURL, "release", "abc", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := fakeNetwork(t, "", func(*http.Request) (int, http.Header, string) { return 200, nil, tc.body })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.want == context.Canceled {
				n.progress = func(string, float64) { cancel() }
			}
			asset := candidate{URL: tc.url, Size: 3, Hash: storage.Digest([]byte("abc"))}
			_, err := n.download(ctx, asset, tc.kind)
			if !errors.Is(err, tc.want) || len(n.takeDownloads()) != 0 {
				t.Fatalf("unexpected result or recorded an ineligible transfer: %v", err)
			}
		})
	}
}
