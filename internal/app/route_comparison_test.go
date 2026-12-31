package app

import (
	"context"
	"encoding/json"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeImportOfficialHistory(t *testing.T) {
	c := defaultSettings()
	c.Mode, c.Strategy = transport.System, transport.Automatic
	now := time.Now()
	c.TimingsAt = now
	c.Timings = map[string]transport.Measurement{transport.Only + "/release": {MS: 900}, "api": {MS: 30}, "mirror/release": {MS: 800}}
	c.Mirrors = []transport.Endpoint{{Name: "mirror", Release: true}}
	c.Comparison = &transport.RouteComparison{
		Configured: transport.Measurement{MS: 5, At: now.Add(-time.Second)},
		Direct:     transport.Measurement{MS: 3, At: now.Add(time.Second)},
	}
	importOfficialHistory(&c)
	n := network{cfg: c}
	routes := n.routes("https://github.com/owner/example", "release")
	if c.Comparison != nil || c.Timings[transport.Only+"/release"].MS != 900 || c.Timings[transport.OfficialDirect+"/release"].MS != 3 || !c.Timings["api"].At.Equal(now) || !c.TimingsAt.Equal(now.Add(time.Second)) || len(routes) != 2 || routes[0].Name != "mirror" {
		t.Fatal("old proxy result overwrote a newer record or a direct time changed actual routing")
	}
}
func TestCompareOfficialRoutes(t *testing.T) {
	const body = "zip"
	m := official[0]
	name := strings.ReplaceAll(m.Archive, "{tag}", "v1.2.3")
	api := releasesURL(m.Repo, 1)
	base := "https://github.com/" + m.Repo + "/releases/download/v1.2.3/"
	asset, sums := base+name, base+"SHA256SUMS.txt"
	metadata, err := json.Marshal([]release{{Tag: "v1.2.3", Assets: []artifact{
		{Name: name, URL: asset, Size: int64(len(body))},
		{Name: "SHA256SUMS.txt", URL: sums},
	}}})
	must(t, err)
	for _, tc := range []struct {
		name, configuredErr, directErr string
	}{
		{"success", "", ""},
		{"direct only", "", ""},
		{"proxy failure", "HTTP 503", ""},
		{"corrupt direct sample", "", badHash.Error()},
		{"direct API redirect", "", "HTTP 302"},
		{"cancel", "", ""},
		{"missing checksum", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := platform.DataDir
			platform.DataDir = t.TempDir()
			t.Cleanup(func() { platform.DataDir = before })
			cfg := defaultSettings()
			cfg.Mode, cfg.Proxy = transport.Custom, "http://proxy.invalid:8080"
			cfg.User, cfg.Password, cfg.Token = "private-user", "private-password", "github_pat_private"
			cfg.Strategy = "mirror"
			cfg.Mirrors = []transport.Endpoint{{Name: cfg.Strategy, Address: "https://mirror.invalid/", Raw: true}}
			cfg.Timings = map[string]transport.Measurement{transport.Only + "/release": {MS: 91}}
			cfg.TimingsAt = time.Now()
			cfg.Downloads = map[string]transport.Measurement{"mirror": {MS: 42}}
			configured, err := connect(cfg, func(string, float64) {})
			must(t, err)
			direct, err := newDirectProbe(cfg.TimeoutSeconds)
			must(t, err)
			if direct.client.Transport.(*http.Transport).Proxy != nil || direct.cfg.Token != "" || direct.cfg.Proxy != "" || direct.cfg.User != "" || direct.cfg.Password != "" || len(direct.cfg.Mirrors) != 0 {
				t.Fatal("direct connection inherited a proxy, credentials or mirrors")
			}

			route := ""
			if tc.name == "direct only" {
				route = transport.OfficialDirect
			}
			// A batch compares both paths concurrently; individual rows stand alone.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			var arrived atomic.Int32
			both := make(chan struct{})
			var configuredURLs, directURLs []string
			serve := func(isDirect bool, urls *[]string) fakeServer {
				return func(r *http.Request) (int, http.Header, string) {
					addr := r.URL.String()
					*urls = append(*urls, addr)
					auth := r.Header.Get("Authorization")
					if addr == api {
						if isDirect && auth != "" || !isDirect && auth != "Bearer "+cfg.Token {
							t.Error("wrong authentication for route")
						}
						return 200, nil, string(metadata)
					}
					if auth != "" || r.Header.Get("Proxy-Authorization") != "" || r.URL.User != nil {
						t.Error("credentials sent with public download")
					}
					if r.URL.Host == "raw.githubusercontent.com" || !isDirect && r.URL.Host == "mirror.invalid" {
						return 503, nil, ""
					}
					if addr == sums {
						if tc.name == "missing checksum" {
							return 200, nil, "private response"
						}
						return 200, nil, storage.Digest([]byte(body)) + "  " + name
					}
					if addr != asset {
						t.Error("unexpected API, mirror or attachment request")
						return 404, nil, ""
					}
					if route != "" || arrived.Add(1) == 2 {
						close(both)
					}
					select {
					case <-both:
					case <-ctx.Done():
						return 408, nil, ""
					}
					switch {
					case tc.name == "cancel":
						cancel()
					case !isDirect && tc.name == "proxy failure":
						return 503, nil, "private response"
					case isDirect && tc.name == "corrupt direct sample":
						return 200, nil, "bad"
					case isDirect && tc.name == "direct API redirect":
						return 302, http.Header{"Location": {api}}, ""
					}
					return 200, nil, body
				}
			}
			configured.client.Transport = serve(false, &configuredURLs)
			direct.client.Transport = serve(true, &directURLs)
			res := configured.measureTargets(ctx, route, direct)
			if tc.name == "cancel" {
				if ctx.Err() != context.Canceled || len(configuredURLs) != 3 || len(directURLs) != 1 {
					t.Fatalf("continued after cancellation: %v %v", configuredURLs, directURLs)
				}
				return
			}
			check := func(key, wantErr string) {
				t.Helper()
				got := res[key+"/release"]
				if got.Err != wantErr || wantErr == "" && (got.MS < 1 || got.Bytes != int64(len(body))) || res[key+"/raw"].Err != "HTTP 503" {
					t.Fatalf("wrong result for %s: %+v", key, res)
				}
			}
			if tc.name == "direct only" {
				if len(configuredURLs) != 0 || len(directURLs) != 4 || !slices.Equal(directURLs[:3], []string{api, sums, asset}) || len(res) != 2 {
					t.Fatalf("other routes reached or overwritten: %v %v %v", configuredURLs, directURLs, res)
				}
				check(transport.OfficialDirect, "")
				return
			}
			if tc.name == "missing checksum" {
				if slices.Contains(configuredURLs, asset) || slices.Contains(directURLs, asset) || res[transport.OfficialDirect+"/release"].Err == "" || res[transport.Only+"/release"].Err == "" {
					t.Fatal("unverified sample downloaded or published")
				}
				return
			}
			if len(configuredURLs) != 5 || len(directURLs) != 2 || !slices.Equal(configuredURLs[:3], []string{api, sums, asset}) || directURLs[0] != asset || directURLs[1] != configuredURLs[3] || configuredURLs[4] != "https://mirror.invalid/"+directURLs[1] || len(res) != 6 {
				t.Fatalf("batch did not share a verified sample or isolate mirrors: %v %v", configuredURLs, directURLs)
			}
			check(transport.Only, tc.configuredErr)
			check(transport.OfficialDirect, tc.directErr)
		})
	}
}
