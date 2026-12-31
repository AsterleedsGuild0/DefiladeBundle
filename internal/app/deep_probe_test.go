package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type deepServer func(*http.Request) *http.Response

func (serve deepServer) RoundTrip(req *http.Request) (*http.Response, error) {
	r := serve(req)
	r.Request = req
	return r, nil
}

func deepResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
}

// An endless stream makes any read past the cap observable, even for 200.
type deepStream struct {
	delay  time.Duration
	read   int
	closed bool
}

func (s *deepStream) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	clear(p)
	copy(p, "PK\x03\x04")
	s.read += len(p)
	return len(p), nil
}
func (s *deepStream) Close() error { s.closed = true; return nil }

func TestDeepRangeBudget(t *testing.T) {
	const block = 32 << 10
	for _, tc := range []struct {
		name   string
		status int
		delay  time.Duration
		blocks int
	}{
		{"range ignored", 200, time.Millisecond, 64},
		{"fast range", 206, time.Millisecond, 64},
		{"exclude initial read", 206, 25 * time.Millisecond, 9},
		{"minimum size", 200, 50 * time.Millisecond, 8},
		{"timeout", 206, 16 * time.Second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream := &deepStream{delay: tc.delay}
				asset := candidate{Size: 8 << 20, URL: "https://github.com/release"}
				n := network{cfg: transport.Settings{TimeoutSeconds: 600}, client: &http.Client{}}
				requests := 0
				n.client.Transport = deepServer(func(req *http.Request) *http.Response {
					requests++
					if req.Header.Get("Range") != "bytes=0-2097151" || req.Header.Get("Accept-Encoding") != "identity" {
						t.Fatal(req.Header)
					}
					r := &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: stream, ContentLength: asset.Size}
					if tc.status == 206 {
						r.Header.Set("Content-Range", "bytes 0-2097151/8388608")
						r.ContentLength = 2 << 20
					}
					return r
				})
				v, err := n.deepRange(t.Context(), asset.URL, asset, make([]byte, block))
				if requests != 1 || !stream.closed || stream.read != tc.blocks*block {
					t.Fatalf("requests=%d stream=%+v", requests, stream)
				}
				if tc.name == "timeout" {
					if !errors.Is(err, context.DeadlineExceeded) || v.Bytes != 0 {
						t.Fatalf("timed-out sample: %+v %v", v, err)
					}
					return
				}
				must(t, err)
				elapsed := time.Duration(tc.blocks) * tc.delay
				if v.Bytes != int64(stream.read) || v.MS != elapsed.Milliseconds() || v.ElapsedNS != int64(elapsed) || v.Phases.BodyBytes != v.Bytes-block || v.Phases.BodyNS != int64(elapsed-tc.delay) {
					t.Fatalf("unexpected rate window: %+v", v)
				}
			})
		})
	}
}

func TestDeepRangeValidation(t *testing.T) {
	const zip = "PK\x03\x04data"
	asset := candidate{URL: "https://github.com/release", Size: int64(len(zip)), Hash: storage.Digest([]byte(zip))}
	for _, tc := range []struct {
		name   string
		status int
		change func(*http.Response)
		valid  bool
	}{
		{"complete", 200, nil, true},
		{"complete range", 206, nil, true},
		{"chunked", 206, func(r *http.Response) { r.ContentLength = -1 }, true},
		{"not modified", 304, nil, false},
		{"error", 502, nil, false},
		{"short declared length", 200, func(r *http.Response) { r.ContentLength-- }, false},
		{"long declared length", 206, func(r *http.Response) { r.ContentLength++ }, false},
		{"missing range", 206, func(r *http.Response) { r.Header.Del("Content-Range") }, false},
		{"wrong interval", 206, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 1-7/8") }, false},
		{"wrong total", 206, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 0-7/9") }, false},
		{"duplicate range", 206, func(r *http.Response) { r.Header.Add("Content-Range", "bytes 0-7/8") }, false},
		{"unexpected range", 200, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 0-7/8") }, false},
		{"encoded", 206, func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") }, false},
		{"decoded", 200, func(r *http.Response) { r.Uncompressed = true }, false},
		{"html", 200, func(r *http.Response) { r.Header.Set("Content-Type", "text/html; charset=utf-8") }, false},
		{"truncated", 206, func(r *http.Response) { r.Body = io.NopCloser(strings.NewReader(zip[:6])) }, false},
		{"overlong", 200, func(r *http.Response) { r.ContentLength = -1; r.Body = io.NopCloser(strings.NewReader(zip + "x")) }, false},
		{"wrong digest", 206, func(r *http.Response) { r.Body = io.NopCloser(strings.NewReader(zip[:7] + "x")) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := network{client: &http.Client{Transport: deepServer(func(req *http.Request) *http.Response {
				if req.Header.Get("Range") != "bytes=0-7" {
					t.Fatal(req.Header)
				}
				r := deepResponse(tc.status, zip)
				if tc.status == 206 {
					r.Header.Set("Content-Range", "bytes 0-7/8")
				}
				if tc.change != nil {
					tc.change(r)
				}
				return r
			})}}
			// Split the ZIP signature across several reads.
			v, err := n.deepRange(t.Context(), asset.URL, asset, make([]byte, 2))
			if tc.valid && (err != nil || v.Bytes != asset.Size || v.Phases.BodyBytes != asset.Size-2) || !tc.valid && (err == nil || v.Bytes != 0) {
				t.Fatalf("got %+v %v", v, err)
			}
		})
	}
	gz := "\x1f\x8b\x08\x00test"
	linux := candidate{Name: "manager.tar.gz", Size: int64(len(gz)), Hash: storage.Digest([]byte(gz))}
	if _, err := readDeepSample(t.Context(), strings.NewReader(gz), make([]byte, 2), linux, linux.Size); err != nil {
		t.Fatal(err)
	}
	if _, err := readDeepSample(t.Context(), strings.NewReader(zip), make([]byte, 2), linux, linux.Size); probeError(err) != "附件格式与发布包不符" {
		t.Fatalf("accepted ZIP data for gzip package: %v", err)
	}
	// Long enough for a successful partial sample; only the prefix is wrong.
	body := io.MultiReader(strings.NewReader("<html>"), &deepStream{})
	if _, err := readDeepSample(t.Context(), body, make([]byte, 32<<10), candidate{Size: 8 << 20}, deepMaxBytes); err == nil {
		t.Fatal("accepted a disguised HTML response as a partial ZIP sample")
	}
}

func TestDeepProbeQuotaSize(t *testing.T) {
	name := strings.ReplaceAll(managerMod.Archive, "{tag}", "v1.2.3")
	for _, tc := range []struct {
		name string
		size int64
	}{{"official HEAD", 8 << 20}, {"missing length", -1}} {
		t.Run(tc.name, func(t *testing.T) {
			n := fakeNetwork(t, "", nil)
			var heads int
			n.client.Transport = deepServer(func(r *http.Request) *http.Response {
				switch r.URL.String() {
				case releasesURL(project, 1):
					reply := deepResponse(403, "")
					reply.Header = quotaHeaders("0", "60", time.Now().Add(time.Hour))
					return reply
				case "https://github.com/" + project + "/releases/latest/download/SHA256SUMS.txt":
					return deepResponse(200, storage.Digest([]byte("zip"))+"  "+name)
				case "https://github.com/" + project + "/releases/download/v1.2.3/" + name:
					heads++
					if r.Method != http.MethodHead || r.Header.Get("Authorization") != "" || r.Header.Get("Range") != "" {
						t.Fatal("metadata fallback downloaded or authenticated the sample")
					}
					reply := deepResponse(200, "")
					reply.ContentLength = tc.size
					return reply
				}
				t.Fatalf("unexpected destination %s", r.URL.Host)
				return nil
			})
			asset, err := n.deepAsset(t.Context())
			if heads != 1 || (tc.size < 0) != (err != nil) || err == nil && asset.Size != tc.size {
				t.Fatalf("size %d, heads %d, err %v", asset.Size, heads, err)
			}
		})
	}
}

func TestDeepProbeRoutes(t *testing.T) {
	zip := "PK\x03\x04sample"
	if strings.HasSuffix(managerMod.Archive, ".tar.gz") {
		zip = "\x1f\x8b\x08\x00sample"
	}
	const cdn = "https://release-assets.githubusercontent.com/asset?sig=private"
	const mirror = "https://mirror.invalid/"
	name := strings.ReplaceAll(managerMod.Archive, "{tag}", "v1.2.3")
	base := "https://github.com/" + project + "/releases/download/v1.2.3/"
	asset, sums, api := base+name, base+"SHA256SUMS.txt", releasesURL(project, 1)
	data, err := json.Marshal([]release{{Tag: "v1.2.3", Assets: []artifact{
		{Name: name, URL: asset, Size: int64(len(zip))}, {Name: "SHA256SUMS.txt", URL: sums},
	}}})
	must(t, err)
	for _, scenario := range []string{"direct", "proxy", "cancel", "foreign API", "foreign checksum", "missing checksum"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			n := fakeNetwork(t, "github_pat_private", nil)
			n.cfg.Mirrors = []transport.Endpoint{
				{Name: "raw", Address: "https://raw.invalid/", Raw: true},
				{Name: "disabled", Address: "https://off.invalid/", Release: true, Disabled: true},
				{Name: "https://private.invalid/", Address: mirror, Release: true},
				{Name: "last", Address: "https://last.invalid/", Release: true},
			}
			n.progress = func(s string, _ float64) {
				if strings.Contains(s, "private") {
					t.Fatal("private progress label")
				}
			}
			var requests []string
			serve := func(direct bool) deepServer {
				return func(req *http.Request) *http.Response {
					addr := req.URL.String()
					requests = append(requests, addr)
					redirect := func(to string) *http.Response {
						r := deepResponse(302, "")
						r.Header.Set("Location", to)
						return r
					}
					if !direct && addr == api {
						if req.Header.Get("Authorization") != "Bearer "+n.cfg.Token || req.Header.Get("Range") != "" {
							t.Fatal("wrong API connection or headers")
						}
						if scenario == "foreign API" {
							return redirect(mirror + "metadata")
						}
						return deepResponse(200, string(data))
					}
					if req.Header.Get("Authorization") != "" || req.Header.Get("Proxy-Authorization") != "" || req.URL.User != nil {
						t.Fatal("credentials sent outside configured official API")
					}
					if !direct && addr == sums {
						switch scenario {
						case "foreign checksum":
							return redirect(mirror + "sums")
						case "missing checksum":
							return deepResponse(200, "private response")
						}
						return deepResponse(200, storage.Digest([]byte(zip))+"  "+name)
					}
					if req.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", len(zip)-1) || req.Header.Get("Accept-Encoding") != "identity" {
						t.Fatal("missing range or encoding after redirect")
					}
					if direct {
						if addr != asset {
							t.Fatal("direct route contacted a third party or metadata endpoint")
						}
						return redirect(mirror + "private")
					}
					switch addr {
					case asset:
						return redirect(cdn)
					case cdn, "https://last.invalid/" + asset:
						return deepResponse(200, zip)
					case mirror + asset:
						if scenario == "cancel" {
							cancel()
						}
						return deepResponse(503, "private")
					}
					t.Fatalf("unexpected request %s", addr)
					return nil
				}
			}
			n.client.Transport = serve(false)
			run := (*desktop).deepProbe
			if scenario == "proxy" {
				n.cfg.Mode, n.cfg.Proxy = transport.Custom, "http://proxy.invalid:8080"
				direct, err := newDirectProbe(n.cfg.TimeoutSeconds)
				must(t, err)
				direct.client.Transport = serve(true)
				run = func(a *desktop, ctx context.Context, n *network) (func(), string, error) {
					return a.deepProbeTargets(ctx, n, direct)
				}
			}
			a := newDesktop(n.cfg)
			a.cfg.Deep = map[string]transport.Measurement{"old": {MS: 7}}
			apply, _, err := run(a, ctx, n)
			if a.cfg.Deep["old"].MS != 7 || a.probeRevision.Peek() != 0 {
				t.Fatal("published before UI apply")
			}
			want := []string{api, sums, asset, cdn}
			switch scenario {
			case "foreign API":
				want = want[:1]
			case "foreign checksum", "missing checksum":
				want = want[:2]
			case "cancel":
				want = append(want, mirror+asset)
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			default:
				if scenario == "proxy" {
					want = append(want, asset)
				}
				want = append(want, mirror+asset, "https://last.invalid/"+asset)
			}
			if !slices.Equal(requests, want) {
				t.Fatalf("requests %v, want %v", requests, want)
			}
			if scenario != "proxy" && scenario != "direct" {
				if apply != nil || err == nil || strings.Contains(err.Error(), "private") {
					t.Fatalf("unsafe or published failure: %v", err)
				}
				return
			}
			must(t, err)
			a.cfg.Timings = map[string]transport.Measurement{"api": {MS: 87}}
			apply()
			var c transport.Settings
			must(t, storage.LoadJSON(configFile(), &c))
			if c.Timings["api"].MS != 87 || len(c.Downloads)+len(c.History) != 0 || a.probeRevision.Peek() != 1 || strings.Contains(a.status.Peek(), "private") {
				t.Fatalf("overwrote unrelated results or leaked status: %s", a.status.Peek())
			}
			for _, route := range []string{transport.Only, "last"} {
				if v := c.Deep[route]; v.At.IsZero() || v.Err != "" || v.Bytes != int64(len(zip)) || v.MS < 1 || v.ElapsedNS <= 0 {
					t.Fatalf("%s: %+v", route, v)
				}
			}
			if v := c.Deep[n.cfg.Mirrors[2].Name]; v.At.IsZero() || v.Err != "HTTP 503" || v.Bytes != 0 {
				t.Fatal(v)
			}
			if scenario == "proxy" {
				if len(c.Deep) != 4 || c.Deep[transport.OfficialDirect].Err != "HTTP 302" {
					t.Fatal(c.Deep)
				}
			} else if len(c.Deep) != 3 {
				t.Fatal(c.Deep)
			}
			if _, err := os.Stat(filepath.Join(platform.DataDir, "cache")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected download cache: %v", err)
			}
		})
	}
}
