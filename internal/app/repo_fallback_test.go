package app

import (
	"encoding/json"
	"errors"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRepositoryFallbackAcrossPages(t *testing.T) {
	var seen []string
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/releases")
		page := r.URL.Query().Get("page")
		token := r.Header.Get("Authorization") != ""
		seen = append(seen, fmt.Sprintf("%s/%s:%t", repo, page, token))
		if strings.EqualFold(repo, "o/demo") && token {
			return 403, http.Header{"X-Ratelimit-Remaining": {"4999"}}, `{"message":"Repository policy restriction"}`
		}
		if page == "1" {
			return 200, nil, "[" + strings.Repeat("{},", 99) + "{}]"
		}
		return 200, nil, releaseList(repo, "v1.0.0", false, "sha256:"+storage.Digest([]byte("zip")))
	})
	for _, repo := range []string{"O/Demo", "o/other", "other/demo"} {
		c, err := n.latest(t.Context(), demo(repo))
		must(t, err)
		if c.Version != "v1.0.0" {
			t.Fatal(repo, c)
		}
	}
	_, err := n.metadata(t.Context(), releasesURL("o/demo", 2))
	must(t, err)
	want := []string{"O/Demo/1:true", "O/Demo/1:false", "O/Demo/2:false", "o/other/1:true", "o/other/2:true", "other/demo/1:true", "other/demo/2:true", "o/demo/2:false"}
	if !slices.Equal(seen, want) || strings.Count(strings.Join(n.notices(), ""), "Repository policy restriction") != 1 {
		t.Fatal(seen, n.notices())
	}
}

func TestAnonymousFallbackQuotaDoesNotBlockToken(t *testing.T) {
	for _, status := range []int{403, 429} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var seen []string
			hash := "sha256:" + storage.Digest([]byte("zip"))
			n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
				if r.URL.Host != "api.github.com" {
					return 404, nil, ""
				}
				token := r.Header.Get("Authorization") != ""
				seen = append(seen, fmt.Sprintf("%s:%t", r.URL.Path, token))
				if !token {
					return status, http.Header{"X-Ratelimit-Remaining": {"0"}}, `{"message":"API rate limit exceeded"}`
				}
				if r.URL.Path == "/repos/o/open/releases" {
					return 200, nil, releaseList("o/open", "v2.0.0", false, hash)
				}
				return 403, nil, `{"message":"Repository policy restriction"}`
			})
			body := json.RawMessage(releaseList("o/cached", "v1.0.0", false, hash))
			must(t, storage.SaveJSON(cacheFile(releasesURL("o/cached", 1)), cached{`"etag"`, body, time.Now()}))
			for range 2 {
				c, err := n.latest(t.Context(), demo("o/cached"))
				must(t, err)
				if c.Version != "v1.0.0" {
					t.Fatal(c)
				}
			}
			// A second denial still reports both failures, without another anonymous request.
			_, err := n.latest(t.Context(), demo("o/denied"))
			var q *quotaError
			if !errors.As(err, &q) || q.status != status || !strings.Contains(err.Error(), "Repository policy restriction") {
				t.Fatal(err)
			}
			c, err := n.latest(t.Context(), demo("o/open"))
			must(t, err)
			want := []string{"/repos/o/cached/releases:true", "/repos/o/cached/releases:false", "/repos/o/denied/releases:true", "/repos/o/open/releases:true"}
			if c.Version != "v2.0.0" || !slices.Equal(seen, want) {
				t.Fatal(c, seen)
			}
		})
	}
}

func TestSecondaryLimitDuringFallbackStopsAllRepositories(t *testing.T) {
	calls := 0
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if r.URL.Host != "api.github.com" {
			return 200, nil, storage.Digest([]byte("zip")) + "  Demo-v1.0.0.zip\n"
		}
		calls++
		if r.Header.Get("Authorization") != "" {
			return 403, nil, `{"message":"Repository policy restriction"}`
		}
		return 429, http.Header{"Retry-After": {"60"}}, ""
	})
	for _, repo := range []string{"o/restricted", "o/other"} {
		c, err := n.latest(t.Context(), demo(repo))
		must(t, err)
		if c.Version != "v1.0.0" {
			t.Fatal(repo, c)
		}
	}
	if calls != 2 || !strings.Contains(strings.Join(n.notices(), ""), "次级限流") {
		t.Fatal(calls, n.notices())
	}
}

func TestOnlyAuthenticated401DisablesTokenGlobally(t *testing.T) {
	for _, tc := range []struct {
		token, anonymous int
		otherUsesToken   bool
	}{{401, 403, false}, {403, 401, true}} {
		var seen []bool
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			token := r.Header.Get("Authorization") != ""
			seen = append(seen, token)
			if r.URL.Path == "/repos/o/other/releases" {
				return 200, nil, "[]"
			}
			if token {
				return tc.token, nil, `{"message":"Signed request rejected"}`
			}
			return tc.anonymous, nil, `{"message":"Anonymous rejected"}`
		})
		_, err := n.metadata(t.Context(), releasesURL("o/demo", 1))
		if err == nil || !strings.Contains(err.Error(), "Signed request rejected") || !strings.Contains(err.Error(), "Anonymous rejected") {
			t.Fatal(tc, err)
		}
		_, err = n.metadata(t.Context(), releasesURL("o/other", 1))
		must(t, err)
		if !slices.Equal(seen, []bool{true, false, tc.otherUsesToken}) {
			t.Fatal(tc, seen)
		}
	}
}

func TestProbeFallbackKeepsDetailsOutOfTimings(t *testing.T) {
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if r.Header.Get("Authorization") != "" {
			return 403, nil, `{"message":"Repository policy restriction"}`
		}
		return 404, nil, `{"message":"Anonymous lookup failed"}`
	})
	results := n.measure(t.Context(), transport.Only)
	b, err := json.Marshal(results)
	must(t, err)
	if !strings.Contains(n.probeDetail, "Anonymous lookup failed") || strings.Contains(n.probeDetail, "Repository policy restriction") ||
		strings.Contains(string(b), "Anonymous lookup failed") || strings.Contains(string(b), "Repository policy restriction") {
		t.Fatal(n.probeDetail, results)
	}
}

func TestTokenLimitKeepsDeniedRepositoryAnonymous(t *testing.T) {
	var anonymous int
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if r.Header.Get("Authorization") == "" {
			anonymous++
			return 200, nil, "[]"
		}
		if r.URL.Path == "/repos/o/denied/releases" {
			return 403, nil, ""
		}
		return 403, http.Header{"X-Ratelimit-Remaining": {"0"}}, ""
	})
	_, err := n.metadata(t.Context(), releasesURL("o/denied", 1))
	must(t, err)
	_, err = n.metadata(t.Context(), releasesURL("o/limited", 1))
	var q *quotaError
	if !errors.As(err, &q) {
		t.Fatal(err)
	}
	_, err = n.metadata(t.Context(), releasesURL("o/denied", 2))
	must(t, err)
	if anonymous != 2 {
		t.Fatal(anonymous)
	}
}
