package app

import (
	"context"
	"encoding/json"
	"errors"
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
			cfg.Mirrors = []transport.Endpoint{{Name: cfg.Strategy, Address: "https://mirror.invalid/", Release: true}}
			cfg.Timings = map[string]transport.Measurement{transport.Only + "/release": {MS: 91}}
			cfg.TimingsAt = time.Now()
			cfg.Downloads = map[string]transport.Measurement{"mirror": {MS: 42}}
			cfg.Comparison = &transport.RouteComparison{Direct: transport.Measurement{MS: 87}}
			a := newDesktop(cfg)
			a.probeQuota = "prior quota"
			configured, err := connect(cfg, nil)
			must(t, err)
			direct, err := newComparisonDirect(cfg.TimeoutSeconds)
			must(t, err)
			if direct.client.Transport.(*http.Transport).Proxy != nil || direct.cfg.Token != "" || direct.cfg.Proxy != "" || direct.cfg.User != "" || direct.cfg.Password != "" || len(direct.cfg.Mirrors) != 0 {
				t.Fatal("direct connection inherited a proxy, credentials or mirrors")
			}

			// Neither response is available until both requests are in flight.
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
					if !isDirect && addr == api {
						if auth != "Bearer "+cfg.Token {
							t.Error("missing configured API authentication")
						}
						return 200, nil, string(metadata)
					}
					if auth != "" || r.Header.Get("Proxy-Authorization") != "" || r.URL.User != nil {
						t.Error("credentials sent with public download")
					}
					if !isDirect && addr == sums {
						if tc.name == "missing checksum" {
							return 200, nil, "private response"
						}
						return 200, nil, storage.Digest([]byte(body)) + "  " + name
					}
					if addr != asset {
						t.Error("unexpected API, mirror or attachment request")
						return 404, nil, ""
					}
					if arrived.Add(1) == 2 {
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
			apply, _, err := a.compareOfficialRoutes(ctx, configured, direct)
			if a.cfg.Comparison != cfg.Comparison || a.probeRevision.Peek() != 0 {
				t.Fatal("comparison published before apply")
			}
			if tc.name == "missing checksum" {
				if err == nil || strings.Contains(err.Error(), "private") || apply != nil || len(directURLs) != 0 || !slices.Equal(configuredURLs, []string{api, sums}) {
					t.Fatal("unverified sample downloaded or published")
				}
				return
			}
			if !slices.Equal(configuredURLs, []string{api, sums, asset}) || !slices.Equal(directURLs, []string{asset}) {
				t.Fatal("expected a single configured lookup and two identical official downloads")
			}
			if tc.name == "cancel" {
				if !errors.Is(err, context.Canceled) || apply != nil {
					t.Fatal("canceled comparison should retain the previous result")
				}
				return
			}
			must(t, err)
			apply()
			var saved transport.Settings
			must(t, storage.LoadJSON(configFile(), &saved))
			if saved.Comparison == nil || a.probeRevision.Peek() != 1 || a.probeQuota != "prior quota" || saved.Timings[transport.Only+"/release"].MS != 91 || !saved.TimingsAt.Equal(cfg.TimingsAt) || saved.Downloads["mirror"].MS != 42 {
				t.Fatal("comparison not published independently of route history and quota")
			}
			if saved.Mode != cfg.Mode || saved.Proxy != cfg.Proxy || saved.Strategy != cfg.Strategy || a.cfg.Token != cfg.Token || a.cfg.Password != cfg.Password || strings.Contains(a.status.Peek(), "private") || strings.Contains(a.status.Peek(), ".invalid") {
				t.Fatal("network settings changed or private information displayed")
			}
			check := func(got transport.Measurement, wantErr string) {
				t.Helper()
				if got.At.IsZero() || got.Err != wantErr || wantErr == "" && (got.MS < 1 || got.Bytes != int64(len(body))) {
					t.Fatal("wrong result or missing timestamp for official attachment")
				}
			}
			check(saved.Comparison.Configured, tc.configuredErr)
			check(saved.Comparison.Direct, tc.directErr)
		})
	}
}
