package main

import (
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func quotaHeaders(remaining, limit string, reset time.Time) http.Header {
	return http.Header{
		"X-Ratelimit-Resource":  {"core"},
		"X-Ratelimit-Remaining": {remaining},
		"X-Ratelimit-Limit":     {limit},
		"X-Ratelimit-Reset":     {strconv.FormatInt(reset.Unix(), 10)},
	}
}

func TestQuotaText(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	h := quotaHeaders("4999", "5000", reset)
	h.Set("ETag", `"v1"`)
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if r.Header.Get("If-None-Match") != "" {
			return 304, quotaHeaders("4997", "5000", reset), ""
		}
		return 200, h, "[]"
	})
	for _, left := range []string{"4999", "4997"} {
		_, e := n.metadata(t.Context(), releasesURL("o/r", 1))
		must(t, e)
		if got := n.quotaText(); got != "GitHub API（令牌）剩余 "+left+"/5000，"+reset.Format("15:04")+" 重置" {
			t.Fatal(got)
		}
	}
}

func TestQuotaRetry(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	for _, status := range []int{401, 403} {
		calls := 0
		n := fakeNetwork(t, "github_pat_rejected", func(r *http.Request) (int, http.Header, string) {
			calls++
			if r.Header.Get("Authorization") != "" {
				return status, quotaHeaders("4999", "5000", reset), ""
			}
			return 200, quotaHeaders("52", "60", reset), "[]"
		})
		_, e := n.metadata(t.Context(), releasesURL("o/r", 1))
		must(t, e)
		if got := n.quotaText(); calls != 2 || got != "GitHub API（匿名）剩余 52/60，"+reset.Format("15:04")+" 重置" {
			t.Fatal(status, calls, got)
		}
	}
}

func TestQuotaRetryKeepsPreviousTokenUsage(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		if r.Header.Get("Authorization") == "" {
			return 200, quotaHeaders("52", "60", reset), "[]"
		}
		if r.URL.Path == "/repos/o/r/releases" {
			return 200, quotaHeaders("4998", "5000", reset), "[]"
		}
		return 401, quotaHeaders("0", "60", reset), ""
	})
	for _, repo := range []string{"o/r", "o/other"} {
		_, e := n.metadata(t.Context(), releasesURL(repo, 1))
		must(t, e)
	}
	at := reset.Format("15:04")
	want := "GitHub API（令牌）剩余 4998/5000，" + at + " 重置\nGitHub API（匿名）剩余 52/60，" + at + " 重置"
	if got := n.quotaText(); got != want {
		t.Fatal(got)
	}
}

func TestQuotaAnonymousLimitKeepsTokenUsage(t *testing.T) {
	req, e := http.NewRequest(http.MethodGet, githubAPI, nil)
	must(t, e)
	reset := time.Now().Add(20 * time.Minute)
	var n network
	req.Header.Set("Authorization", "Bearer github_pat_good")
	n.observeQuota(&http.Response{Request: req, StatusCode: 200, Header: quotaHeaders("4999", "5000", reset)})
	req.Header.Del("Authorization")
	n.observeQuota(&http.Response{Request: req, StatusCode: 429, Header: quotaHeaders("0", "60", reset)})
	n.observeQuota(&http.Response{Request: req, StatusCode: 200, Header: quotaHeaders("59", "60", reset.Add(48*time.Hour))})
	at := reset.Format("15:04")
	want := "GitHub API（令牌）剩余 4999/5000，" + at + " 重置\nGitHub API（匿名）剩余 0/60，" + at + " 重置"
	if got := n.quotaText(); got != want {
		t.Fatal(got)
	}
	n.usage.token.reset = time.Now().Add(-time.Minute)
	if got := n.quotaText(); got != "GitHub API（匿名）剩余 0/60，"+at+" 重置" {
		t.Fatal(got)
	}
}

func TestQuotaExhausted(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	for _, status := range []int{403, 429} {
		n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
			return status, quotaHeaders("0", "5000", reset), ""
		})
		_, e := n.metadata(t.Context(), releasesURL("o/r", 1))
		var quota *quotaError
		if got := n.quotaText(); !errors.As(e, &quota) || got != "GitHub API（令牌）剩余 0/5000，"+reset.Format("15:04")+" 重置" {
			t.Fatal(status, e, got)
		}
	}
}

func TestQuotaRedirects(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		switch r.URL.Path {
		case "/outside":
			return 301, http.Header{"Location": {"https://mirror.example/data"}}, ""
		case "/inside":
			return 301, http.Header{"Location": {githubAPI + "data"}}, ""
		}
		return 200, quotaHeaders("43", "60", reset), "[]"
	})
	for _, addr := range []string{githubAPI + "outside", "https://mirror.example/inside"} {
		_, e := n.metadata(t.Context(), addr)
		must(t, e)
		if got := n.quotaText(); got != "" {
			t.Fatal(addr, got)
		}
	}
}

func TestQuotaInvalid(t *testing.T) {
	req, e := http.NewRequest(http.MethodGet, githubAPI, nil)
	must(t, e)
	reset := time.Now().Add(20 * time.Minute)
	var n network
	for _, status := range []int{401, 403, 429, 500} {
		n.observeQuota(&http.Response{Request: req, StatusCode: status, Header: quotaHeaders("59", "60", reset)})
		if got := n.quotaText(); got != "" {
			t.Fatal(status, got)
		}
	}
	req.Header.Add("Authorization", "Bearer github_pat_good")
	req.Header.Add("Authorization", "Bearer github_pat_other")
	n.observeQuota(&http.Response{Request: req, StatusCode: 200, Header: quotaHeaders("4999", "5000", reset)})
	if got := n.quotaText(); got != "" {
		t.Fatal(got)
	}
	req.Header.Del("Authorization")
	ambiguous := quotaHeaders("59", "60", reset)
	ambiguous.Add("X-RateLimit-Remaining", "0")
	n.observeQuota(&http.Response{Request: req, StatusCode: 200, Header: ambiguous})
	if got := n.quotaText(); got != "" {
		t.Fatal(got)
	}
	for _, tc := range []struct{ field, value string }{
		{"Resource", "search"}, {"Resource", ""}, {"Limit", "0"}, {"Limit", "58"},
		{"Remaining", "-1"}, {"Remaining", "+2"}, {"Remaining", ""}, {"Remaining", "3.5"},
		{"Limit", "18446744073709551616"}, {"Reset", "1"}, {"Reset", "bad"},
		{"Reset", strconv.FormatInt(reset.UnixMilli(), 10)},
	} {
		h := quotaHeaders("59", "60", reset)
		h.Set("X-RateLimit-"+tc.field, tc.value)
		n.observeQuota(&http.Response{Request: req, StatusCode: 200, Header: h})
		if got := n.quotaText(); got != "" {
			t.Fatal(tc, got)
		}
	}
}
