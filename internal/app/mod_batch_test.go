package app

import (
	"context"
	"errors"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func batchRows(ids ...string) map[string]item {
	rows := make(map[string]item, len(ids))
	for _, id := range ids {
		m := demo("o/" + id)
		m.ID, m.Name = id, id
		rows[id] = item{Mod: m}
	}
	return rows
}

func TestCheckModsPriorityAndFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var started atomic.Int32
		hash := storage.Digest([]byte("zip"))
		n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
			started.Add(1)
			<-release
			repo := githubRepo(r.URL.Path)
			switch repo {
			case "o/z":
				if r.URL.Query().Get("page") == "1" {
					page := releaseList(repo, "v3.0.0", false, "sha256:"+hash)
					return 200, nil, strings.TrimSuffix(page, "]") + strings.Repeat(",{}", 99) + "]"
				}
				return 503, nil, ""
			case "o/x", "o/a":
				return 200, nil, "[]"
			}
			return 200, nil, releaseList(repo, "v1.0.0", false, "sha256:"+hash)
		})
		var progress []string
		n.progress = func(msg string, _ float64) { progress = append(progress, msg) }
		rows := batchRows("y", "z", "x", "a", "b")
		rows["static"] = item{Mod: mod{ID: "static", Name: "static", Provider: "https", URL: "https://example.com/a.zip", Version: "v1.2.0", SHA256: hash, Size: 3}}
		rows["manual"] = item{Mod: mod{Provider: "manual"}}
		rows["community"] = item{Registry: &registryRecord{}}
		rows["conflict"] = item{Err: "来源冲突"}
		var issues []string
		var err error
		go func() {
			issues, err = n.checkMods(t.Context(), rows, func(id string) bool { return id == "x" || id == "z" || id == "y" })
		}()
		synctest.Wait()
		active := started.Load()
		first := slices.Clone(progress)
		close(release)
		synctest.Wait()
		must(t, err)
		if active != 3 || !slices.Equal(first, []string{"检查 x", "检查 y", "检查 z"}) || !slices.Equal(progress, append(first, "检查 a", "检查 b", "检查 static")) {
			t.Fatalf("concurrent=%d dispatch=%v", active, progress)
		}
		if !strings.Contains(rows["z"].Err, "503") || rows["z"].Latest != (candidate{}) || !slices.Equal(issues, []string{"x：暂无兼容附件", "z：" + rows["z"].Err, "a：暂无兼容附件"}) {
			t.Fatalf("failed page left a partial candidate or unstable summary: %+v %v", rows["z"], issues)
		}
		if rows["b"].Latest.Hash != hash || rows["y"].Latest.Hash != hash || rows["static"].Latest.Version != "v1.2.0" || rows["conflict"].Err != "来源冲突" || rows["manual"].Err != "" || rows["community"].Err != "" {
			t.Fatal(rows)
		}
	})
}

func TestCheckModsCancellationWaitsForRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var started, finished atomic.Int32
		release := make(chan struct{})
		n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
			started.Add(1)
			<-r.Context().Done()
			<-release
			finished.Add(1)
			return 200, nil, "[]"
		})
		rows := batchRows("a", "b", "c", "d", "e")
		done := make(chan error, 1)
		go func() {
			_, err := n.checkMods(ctx, rows, nil)
			done <- err
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		early := len(done) != 0
		close(release)
		err := <-done
		if early || !errors.Is(err, context.Canceled) || started.Load() != 3 || finished.Load() != 3 || rows["a"].Err != "" {
			t.Fatalf("returned early=%t err=%v started=%d finished=%d rows=%v", early, err, started.Load(), finished.Load(), rows)
		}
	})
}

func TestCheckModsSharesRepositoryNotCandidate(t *testing.T) {
	var api, sums atomic.Int32
	hash := storage.Digest([]byte("zip"))
	n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host != "api.github.com" {
			sums.Add(1)
			return 200, nil, hash + "  Demo-v1.0.0.zip\n"
		}
		api.Add(1)
		return 200, http.Header{"Etag": {`"tag"`}}, releaseList("o/demo", "v1.0.0", false, "")
	})
	rows := batchRows("a", "b", "c", "d")
	for id, it := range rows {
		it.Mod.Repo = "o/demo"
		if id == "b" {
			it.Mod.Repo = "O/Demo"
		}
		if id == "c" {
			it.Mod.Archive = "Other-{tag}.zip"
		}
		rows[id] = it
	}
	issues, err := n.checkMods(t.Context(), rows, nil)
	must(t, err)
	if api.Load() != 1 || sums.Load() != 1 || !slices.Equal(issues, []string{"c：暂无兼容附件"}) || rows["b"].Latest.Hash != hash || rows["d"].Latest.Hash != hash {
		t.Fatalf("api=%d sums=%d issues=%v rows=%v", api.Load(), sums.Load(), issues, rows)
	}
}

func TestCheckModsMixedAuthFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Keep two signed requests in flight while the third worker sees a
		// repository denial, anonymous exhaustion, then a global token failure.
		deny := make(chan struct{})
		release := make(chan struct{})
		reset := time.Now().Add(time.Hour)
		hash := storage.Digest([]byte("zip"))
		var calls atomic.Int32
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			if r.URL.Host != "api.github.com" {
				return 404, nil, ""
			}
			calls.Add(1)
			repo := githubRepo(r.URL.Path)
			if r.Header.Get("Authorization") == "" {
				if repo != "o/a" {
					t.Errorf("unexpected anonymous request for %s", repo)
				}
				return 403, quotaHeaders("0", "60", reset), ""
			}
			switch repo {
			case "o/a":
				<-deny
				return 403, nil, `{"message":"Restricted repo"}`
			case "o/b", "o/c":
				<-release
				return 200, quotaHeaders("4999", "5000", reset), releaseList(repo, "v1.0.0", false, "sha256:"+hash)
			case "o/d":
				return 200, quotaHeaders("4996", "5000", reset), releaseList(repo, "v2.0.0", false, "sha256:"+hash)
			case "o/e":
				return 401, nil, ""
			}
			t.Errorf("token reused for %s after 401", repo)
			return 500, nil, ""
		})
		rows := batchRows("a", "b", "c", "d", "e", "f")
		var issues []string
		var err error
		go func() { issues, err = n.checkMods(t.Context(), rows, nil) }()
		synctest.Wait()
		close(deny)
		synctest.Wait()
		close(release)
		synctest.Wait()
		must(t, err)
		notices := strings.Join(n.notices(), "；")
		if calls.Load() != 6 || len(issues) != 0 || rows["d"].Latest.Version != "v2.0.0" || rows["e"].Err == "" || rows["f"].Err == "" || strings.Count(notices, "Restricted repo") != 1 || strings.Count(notices, "HTTP 401") != 1 || strings.Count(notices, "限额已用完") != 1 {
			t.Fatalf("calls=%d issues=%v notices=%s rows=%v", calls.Load(), issues, notices, rows)
		}
		if usage := n.quotaText(); !strings.Contains(usage, "4996/5000") || !strings.Contains(usage, "0/60") {
			t.Fatal(usage)
		}
	})
}

func TestCheckModsLatePrimaryCannotUndoSecondary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		secondary, primary := make(chan struct{}), make(chan struct{})
		var calls atomic.Int32
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			if r.URL.Host != "api.github.com" {
				if strings.HasPrefix(r.URL.Path, "/o/a/") {
					return 200, nil, storage.Digest([]byte("zip")) + "  Demo-v1.0.0.zip\n"
				}
				return 404, nil, ""
			}
			calls.Add(1)
			if githubRepo(r.URL.Path) == "o/a" {
				<-secondary
				return 429, nil, ""
			}
			<-primary
			return 403, http.Header{"X-Ratelimit-Remaining": {"0"}}, ""
		})
		rows := batchRows("a", "b")
		var issues []string
		var err error
		go func() { issues, err = n.checkMods(t.Context(), rows, nil) }()
		synctest.Wait()
		close(secondary)
		synctest.Wait()
		close(primary)
		synctest.Wait()
		must(t, err)
		_, err = n.get(t.Context(), githubAPI, nil)
		var q *quotaError
		if !errors.As(err, &q) || !q.secondary || calls.Load() != 2 || len(issues) != 0 || rows["a"].Latest.Version != "v1.0.0" || rows["b"].Err == "" {
			t.Fatalf("calls=%d issues=%v err=%v rows=%v", calls.Load(), issues, err, rows)
		}
		notices := n.notices()
		if len(notices) != 2 || !strings.Contains(notices[0], fallbackUnavailable) || !strings.Contains(notices[1], "已改用发布页") {
			t.Fatal(notices)
		}
	})
}
