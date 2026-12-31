package app

import (
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeServer func(*http.Request) (int, http.Header, string)

func (f fakeServer) RoundTrip(r *http.Request) (*http.Response, error) {
	status, h, body := f(r)
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}
func fakeNetwork(t *testing.T, token string, f fakeServer) *network {
	t.Helper()
	before := platform.DataDir
	platform.DataDir = t.TempDir()
	t.Cleanup(func() { platform.DataDir = before })
	cfg := defaultSettings()
	cfg.Token = token
	n, e := connect(cfg, func(string, float64) {})
	must(t, e)
	n.client.Transport = f
	return n
}
func releaseList(repo, tag string, prerelease bool, digest string) string {
	name := "Demo-" + tag + ".zip"
	return fmt.Sprintf(`[{"tag_name":%q,"prerelease":%t,"assets":[{"name":%q,"size":3,"digest":%q,"browser_download_url":"https://github.com/%s/releases/download/%s/%s"},{"name":"SHA256SUMS.txt","browser_download_url":"https://github.com/%s/releases/download/%s/SHA256SUMS.txt"}]}]`, tag, prerelease, name, digest, repo, tag, name, repo, tag)
}
func demo(repo string) mod {
	return mod{Repo: repo, Archive: "Demo-{tag}.zip", Provider: "github", AllowPrerelease: true}
}

func TestGitHubToken(t *testing.T) {
	hash := storage.Digest([]byte("zip"))
	var seen []string
	serve := fakeServer(func(r *http.Request) (int, http.Header, string) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, r.URL.Host+" "+auth)
		switch {
		case r.URL.Host != "api.github.com":
			if strings.HasSuffix(r.URL.Path, "/SHA256SUMS.txt") {
				return 200, nil, hash + "  Demo-v1.0.0.zip\n"
			}
			return 200, nil, releaseList("o/moved", "v1.0.0", false, "sha256:"+hash)
		case auth == "Bearer expired":
			return 401, nil, ""
		case auth == "Bearer blocked":
			return 403, http.Header{"X-Ratelimit-Remaining": {"4999"}}, ""
		case strings.Contains(r.URL.Path, "/moved/"):
			return 301, http.Header{"Location": {"https://elsewhere.example/releases"}}, ""
		}
		return 200, nil, releaseList("o/r", "v1.0.0", false, "")
	})
	n := fakeNetwork(t, "good", serve)
	for _, repo := range []string{"o/r", "o/moved"} {
		c, e := n.latest(t.Context(), demo(repo))
		must(t, e)
		if c.Version != "v1.0.0" || c.Hash != hash {
			t.Fatal(c)
		}
	}
	if !slices.Equal(seen, []string{"api.github.com Bearer good", "github.com ", "api.github.com Bearer good", "elsewhere.example "}) || len(n.notices()) != 0 {
		t.Fatal(seen, n.notices())
	}
	for _, token := range []string{"expired", "blocked"} {
		seen = nil
		n = fakeNetwork(t, token, serve)
		for range 2 {
			_, e := n.latest(t.Context(), demo("o/r"))
			must(t, e)
		}
		if !slices.Equal(seen, []string{"api.github.com Bearer " + token, "api.github.com ", "github.com ", "api.github.com ", "github.com "}) || !strings.Contains(strings.Join(n.notices(), ""), "未接受令牌") {
			t.Fatal(seen, n.notices())
		}
	}
}

func TestGitHubQuota(t *testing.T) {
	hash := storage.Digest([]byte("zip"))
	reset := time.Now().Add(20 * time.Minute)
	calls := 0
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		switch {
		case r.URL.Host == "api.github.com":
			calls++
			return 403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {strconv.FormatInt(reset.Unix(), 10)}}, ""
		case strings.HasPrefix(r.URL.Path, "/o/sums/"):
			return 200, nil, "bad  Demo-v9.0.0.zip\n" + hash + "  Other-v8.0.0.zip\n" + hash + " *Demo-v1.3.0.zip\n"
		}
		return 404, nil, ""
	})
	store := func(repo, tag string, prerelease bool) {
		must(t, storage.SaveJSON(cacheFile(releasesURL(repo, 1)), cached{`"etag"`, json.RawMessage(releaseList(repo, tag, prerelease, "sha256:"+hash)), time.Now()}))
	}
	c, e := n.latest(t.Context(), demo("o/sums"))
	must(t, e)
	if c != (candidate{Version: "v1.3.0", Name: "Demo-v1.3.0.zip", URL: "https://github.com/o/sums/releases/download/v1.3.0/Demo-v1.3.0.zip", Hash: hash}) {
		t.Fatal(c)
	}
	var quota *quotaError
	if _, e = n.latest(t.Context(), demo("o/none")); !errors.As(e, &quota) || !strings.Contains(e.Error(), reset.Format("15:04")) {
		t.Fatal(e)
	}
	// The stored list also knows prereleases, whichever source is newer wins.
	store("o/none", "v0.2.0", true)
	for repo, want := range map[string]string{"o/none": "v0.2.0", "o/sums": "v1.3.0"} {
		if repo == "o/sums" {
			store(repo, "v1.2.0", false)
		}
		if c, e = n.latest(t.Context(), demo(repo)); e != nil || c.Version != want {
			t.Fatal(c, e)
		}
	}
	store("o/sums", "v1.4.0-rc.1", true)
	if c, e = n.latest(t.Context(), demo("o/sums")); e != nil || c.Version != "v1.4.0-rc.1" {
		t.Fatal(c, e)
	}
	if calls != 1 || len(n.notices()) != 1 || !strings.Contains(n.notices()[0], "仅部分项目") {
		t.Fatal(calls, n.notices())
	}
	if res := n.measure(t.Context(), false); res["api"].Err == "" {
		t.Fatal("API reported reachable without quota")
	}
}

func TestSecondaryLimit(t *testing.T) {
	n := fakeNetwork(t, "good", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host != "api.github.com" {
			return 404, nil, ""
		}
		return 429, http.Header{"Retry-After": {"60"}}, ""
	})
	_, e := n.latest(t.Context(), demo("o/r"))
	if n.badToken || n.quota == nil || e == nil || time.Until(n.quota.Reset) > time.Minute {
		t.Fatal(e, n.quota)
	}
	a := newDesktop(defaultSettings())
	tt := ui.NewTester(a.view, 940, 640)
	must(t, tt.Click(widgets.Pages[4]))
	if !tt.HasText("GitHub 令牌（可选）") || !tt.HasText("创建令牌") {
		t.Fatal("token setting missing")
	}
}
