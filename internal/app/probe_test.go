package app

import (
	"encoding/json"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	widgets "github.com/AsterleedsGuild0/DefiladeBundle/internal/ui"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"slices"
	"strings"
	"testing"
	"time"
)

type rawHandshakeEOF struct{ http.RoundTripper }

func (s rawHandshakeEOF) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() != "raw.githubusercontent.com" {
		return s.RoundTripper.RoundTrip(req)
	}
	httptrace.ContextClientTrace(req.Context()).TLSHandshakeStart()
	return nil, io.EOF
}

func TestMeasureTargets(t *testing.T) {
	const body = "zip"
	m := official[0]
	name := strings.ReplaceAll(m.Archive, "{tag}", "v1.2.3")
	api := releasesURL(m.Repo, 1)
	base := "https://github.com/" + m.Repo + "/releases/download/v1.2.3/"
	asset, sums := base+name, base+"SHA256SUMS.txt"
	data, err := json.Marshal([]release{{Tag: "v1.2.3", Assets: []artifact{
		{Name: name, URL: asset, Size: int64(len(body))},
		{Name: "SHA256SUMS.txt", URL: sums},
	}}})
	must(t, err)
	d, err := parseLoader(resources.Baseline)
	must(t, err)
	raw := "https://raw.githubusercontent.com/" + loaderRepo + "/" + d.Commit + "/packages/core/files/dfl/RELEASE"
	const files, source, both = "https://files.invalid/", "https://source.invalid/", "https://both.invalid/"
	for _, tc := range []struct {
		name, route string
		requests    []string
		keys        []string
	}{
		{"all", "", []string{api, sums, asset, raw, files + asset, source + raw, both + asset, both + raw},
			[]string{"api", transport.Only + "/release", transport.Only + "/raw", "files/release", "source/raw", "both/release", "both/raw"}},
		{"official", transport.Only, []string{api, sums, asset, raw}, []string{"api", transport.Only + "/release", transport.Only + "/raw"}},
		{"release", "files", []string{api, sums, files + asset}, []string{"files/release"}},
		{"raw", "source", []string{source + raw}, []string{"source/raw"}},
		{"both", "both", []string{api, sums, both + asset, both + raw}, []string{"both/release", "both/raw"}},
		{"wrong case", "Both", nil, nil},
		{"address", files, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
				addr := r.URL.String()
				requests = append(requests, addr)
				auth := r.Header.Get("Authorization")
				if addr == api {
					if auth != "Bearer github_pat_good" {
						t.Fatal("missing official API token")
					}
					return 200, nil, string(data)
				}
				if auth != "" {
					t.Fatalf("token sent outside official API: %s", addr)
				}
				switch addr {
				case sums:
					return 200, nil, storage.Digest([]byte(body)) + "  " + name + "\n"
				case asset, files + asset:
					return 200, nil, body
				case both + asset:
					return 200, nil, "bad"
				default:
					return 503, nil, ""
				}
			})
			n.cfg.Strategy = transport.Only
			n.cfg.Mirrors = []transport.Endpoint{
				{Name: "files", Address: files, Release: true},
				{Name: "source", Address: source, Raw: true},
				{Name: "both", Address: both, Release: true, Raw: true},
			}
			got := n.measure(t.Context(), tc.route)
			if !slices.Equal(requests, tc.requests) {
				t.Fatalf("requests %v, want %v", requests, tc.requests)
			}
			if len(got) != len(tc.keys) || tc.keys == nil && got != nil {
				t.Fatalf("unexpected measurements: %+v", got)
			}
			for _, key := range tc.keys {
				v := got[key]
				switch {
				case key == "both/release":
					if v.Err != badHash.Error() || v.Bytes != 0 {
						t.Fatalf("accepted corrupt sample: %+v", v)
					}
				case strings.HasSuffix(key, "/raw"):
					if v.Err != "HTTP 503" {
						t.Fatalf("%s: %+v", key, v)
					}
				default:
					if v.MS == 0 || v.Err != "" {
						t.Fatalf("%s: %+v", key, v)
					}
				}
			}
		})
	}
}

func TestMeasureOfficialPartialFailure(t *testing.T) {
	const body = "verified release"
	m := official[0]
	name := strings.ReplaceAll(m.Archive, "{tag}", "v1.2.3")
	asset := artifact{Name: name, URL: "https://github.com/" + m.Repo + "/releases/download/v1.2.3/" + name, Size: int64(len(body)), Digest: "sha256:" + storage.Digest([]byte(body))}
	metadata, err := json.Marshal([]release{{Tag: "v1.2.3", Assets: []artifact{asset}}})
	must(t, err)
	n := fakeNetwork(t, "", func(req *http.Request) (int, http.Header, string) {
		switch req.URL.Hostname() {
		case "api.github.com":
			return 200, nil, string(metadata)
		case "github.com":
			// A synchronous in-memory response can complete in one Windows clock tick.
			time.Sleep(2 * time.Millisecond)
			return 200, nil, body
		case "raw.githubusercontent.com":
			return 503, http.Header{"Retry-After": {"https://example.invalid/?key=private-value"}}, ""
		}
		t.Fatalf("unexpected route %v", req.URL.Hostname())
		return 404, nil, ""
	})
	n.cfg.Mirrors = []transport.Endpoint{{Name: "mirror", Address: "https://mirror.invalid/", Release: true}}
	got := n.measure(t.Context(), transport.Only)
	v := got[transport.Only+"/release"]
	if got["api"].MS < 1 || v.MS < 1 || v.Bytes != int64(len(body)) || v.ElapsedNS <= 0 || got[transport.Only+"/raw"].Err != "HTTP 503" {
		t.Fatalf("unexpected measurements: %+v", got)
	}
	if level, msg := probeSummary(got); level != "提示" || !strings.Contains(msg, "成功 2 项，失败 1 项") {
		t.Fatalf("wrong partial result: %s %s", level, msg)
	}

	n.cfg.Mode, n.cfg.Proxy = transport.Custom, "socks5://127.0.0.1:1080"
	n.client.Transport = rawHandshakeEOF{n.client.Transport}
	a := newDesktop(n.cfg)
	apply, _, err := a.measureRoutes(t.Context(), n, transport.Only)
	must(t, err)
	apply()
	for _, message := range []string{a.status.Peek(), a.activity.Peek()[0].Message} {
		if !strings.Contains(message, "GitHub 官方（代理） · Raw：代理 TLS 握手提前关闭（EOF）") || strings.Contains(message, "socks5://") {
			t.Fatalf("missing Raw failure or redundant proxy advice: %s", message)
		}
	}
}

func TestMeasureReleaseFailure(t *testing.T) {
	m := official[0]
	name := strings.ReplaceAll(m.Archive, "{tag}", "v1.2.3")
	data, err := json.Marshal([]release{{Tag: "v1.2.3", Assets: []artifact{{
		Name: name, URL: "https://github.com/" + m.Repo + "/releases/download/v1.2.3/" + name, Size: 3,
	}}}})
	must(t, err)
	for _, tc := range []struct {
		status int
		body   string
		reason string
	}{
		{200, string(data), "缺少可信 SHA256"},
		{200, "[]", "暂无兼容附件"},
		{503, "", "官方 API 不可用"},
		{403, "", "发布页和本地缓存均未提供可用版本"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			n := fakeNetwork(t, "", func(r *http.Request) (int, http.Header, string) {
				if r.URL.Host == "api.github.com" {
					return tc.status, quotaHeaders("0", "60", time.Now().Add(time.Hour)), tc.body
				}
				return 404, nil, ""
			})
			n.cfg.Mirrors = []transport.Endpoint{{Name: "mirror", Release: true}}
			res := n.measure(t.Context(), "")
			if api := res["api"]; (api.MS > 0 && api.Err == "") != (tc.status == 200) {
				t.Fatal(api)
			}
			for _, route := range []string{transport.Only, "mirror"} {
				if got := probeReason(res[route+"/release"].Err); got != tc.reason {
					t.Fatal(route, got)
				}
			}
			if tc.status == 403 && !strings.Contains(strings.Join(n.notices(), ""), tc.reason) {
				t.Fatal(n.notices())
			}
		})
	}
}

func TestProbeGitHubRefusalDetail(t *testing.T) {
	const message = "Resource not accessible by personal access token"
	reset := time.Now().Add(20 * time.Minute)
	n := fakeNetwork(t, "github_pat_good", func(r *http.Request) (int, http.Header, string) {
		switch {
		case r.URL.Host != "api.github.com":
			return 404, nil, ""
		case r.Header.Get("Authorization") != "":
			return 403, quotaHeaders("4986", "5000", reset), `{"message":"` + message + `: https://github.com/settings/personal-access-tokens/123"}`
		default:
			return 200, quotaHeaders("54", "60", reset), `[]`
		}
	})
	measurements := n.measure(t.Context(), transport.Only)
	if measurements["api"].Err != "" || measurements["api"].MS == 0 {
		t.Fatal("anonymous API response should still count as reachable")
	}
	notice := strings.Join(n.notices(), "")
	a := newDesktop(defaultSettings())
	a.record("检查更新", "提示", notice+"；HTTP 403：另一个仓库")
	logged := a.activity.Peek()[0].Message
	if !strings.Contains(logged, "仅此仓库改用匿名请求；HTTP 403") || strings.Contains(logged, "/123") {
		t.Fatalf("trailing URL damaged the next log entry: %s", logged)
	}
	for _, want := range []string{official[0].Repo, "HTTP 403", message, "4986/5000", reset.Format("15:04"), "匿名"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("missing %q in %s", want, notice)
		}
	}
	if !strings.Contains(n.quotaText(), "54/60") {
		t.Fatal("anonymous quota was lost")
	}
	a.cfg.Timings = measurements
	saved, err := json.Marshal(a.cfg)
	must(t, err)
	if strings.Contains(string(saved), message) {
		t.Fatal("diagnostic persisted in settings")
	}
	a.probeQuota = notice + "\n" + n.quotaText()
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 720)
	defer tt.Close()
	if !tt.HasText(message) || !tt.HasText("54/60") || tt.HasText("github_pat_good") {
		t.Fatal("network page should show the cause alongside the anonymous result")
	}
}

func TestProbeNarrowWindow(t *testing.T) {
	cfg := defaultSettings()
	name := strings.Repeat("长线路名", 12)
	cfg.Mirrors = []transport.Endpoint{{Name: name, Release: true, Raw: true}}
	cfg.Timings = map[string]transport.Measurement{
		name + "/release": {MS: 1000, Bytes: 120<<20 + 16384, ElapsedNS: int64(time.Second), Phases: transport.Phases{FirstByteNS: int64(125 * time.Millisecond), ReadNS: int64(850 * time.Millisecond), BodyBytes: 120 << 20, BodyNS: int64(800 * time.Millisecond)}},
		name + "/raw":     {Err: "请求超时"},
	}
	a := newDesktop(cfg)
	a.page.Set(widgets.Pages[4])
	tt := ui.NewTester(a.view, 940, 640)
	for _, scale := range []float32{1, 1.5, 2} {
		tt.SetScale(scale)
		right := float32(0)
		for _, label := range []string{name, "1000 ms", "120.02 MiB/s", "未深测", name + " 详情", name + " 重新测速"} {
			box, ok := tt.Find(label)
			if !ok || box.W <= 0 || box.X < right || box.X+box.W > 940 {
				t.Fatalf("scale %v: %s %v after %v", scale, label, box, right)
			}
			right = box.X + box.W
		}
		if !tt.HasText("125 ms") || !tt.HasText("失败") || !tt.HasText(name+" · Raw：请求超时") {
			t.Fatal("missing route failure")
		}
	}
}

func TestMeasureQuotaFallbackSample(t *testing.T) {
	const body = "release without a declared size"
	name := strings.ReplaceAll(official[0].Archive, "{tag}", "v1.2.3")
	n := fakeNetwork(t, "", func(req *http.Request) (int, http.Header, string) {
		switch {
		case req.URL.Host == "api.github.com":
			return 403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1900000000"}}, ""
		case strings.HasSuffix(req.URL.Path, "/SHA256SUMS.txt"):
			return 200, nil, storage.Digest([]byte(body)) + "  " + name + "\n"
		case strings.HasSuffix(req.URL.Path, "/"+name):
			time.Sleep(2 * time.Millisecond)
			return 200, nil, body
		}
		return 404, nil, ""
	})
	got := n.measure(t.Context(), transport.Only)
	if n.anonymousQuota.err == nil || probeReason(got["api"].Err) != n.anonymousQuota.err.summary() || got["api"].MS != 0 {
		t.Fatalf("lost API limit or recovery time: %+v", got)
	}
	if !strings.Contains(strings.Join(n.notices(), ""), "已改用发布页或本地缓存") {
		t.Fatal(n.notices())
	}
	if sample := got[transport.Only+"/release"]; sample.Bytes != int64(len(body)) || !strings.HasSuffix(sample.AverageRate(), "/s") {
		t.Fatalf("missing verified fallback sample: %+v", got)
	}
}

func TestProbeRawLatencyOnly(t *testing.T) {
	n := fakeNetwork(t, "", func(*http.Request) (int, http.Header, string) { return 200, nil, "abc" })
	got := n.probe(t.Context(), transport.Endpoint{}, candidate{URL: "https://example.invalid/test", Hash: storage.Digest([]byte("abc"))}, "raw")
	if got.MS < 1 || got.Err != "" || got.Bytes != 0 || got.ElapsedNS != 0 {
		t.Fatalf("expected only raw latency: %+v", got)
	}
}

func TestProbeRejectsIncompleteOrUnverifiedSample(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		size   int64
	}{{206, "abc", 3}, {200, "abc", 4}, {200, "abc", 2}, {200, "xyz", 3}, {200, "xyz", 0}} {
		t.Run(fmt.Sprintf("%d-%s-%d", tc.status, tc.body, tc.size), func(t *testing.T) {
			n := fakeNetwork(t, "", func(*http.Request) (int, http.Header, string) { return tc.status, nil, tc.body })
			got := n.probe(t.Context(), transport.Endpoint{}, candidate{URL: "https://example.invalid/test", Hash: storage.Digest([]byte("abc")), Size: tc.size}, "release")
			if got.Err == "" || got.MS != 0 || got.Bytes != 0 || got.ElapsedNS != 0 {
				t.Fatalf("unverified result was ranked or sampled: %+v", got)
			}
		})
	}
}

func TestProbeSampleDisplay(t *testing.T) {
	verified := transport.Measurement{MS: 1500, Bytes: 4096, ElapsedNS: int64(1500 * time.Millisecond), Phases: transport.Phases{BodyBytes: 3072, BodyNS: int64(500 * time.Millisecond)}}
	if rate := verified.BodyRate(); rate != "6.0 KiB/s" {
		t.Fatalf("included first chunk or request setup in rate: %s", rate)
	}
	for _, p := range []transport.Phases{{}, {BodyBytes: 3072, BodyNS: 999999}, {BodyBytes: 1023, BodyNS: 100000000}, {BodyBytes: 4096, BodyNS: 100000000}} {
		verified.Phases = p
		if rate := verified.BodyRate(); rate != "样本不足" {
			t.Fatalf("unreliable body rate shown: %s", rate)
		}
	}
	verified.Err = "failed"
	if rate := verified.BodyRate(); rate != "—" {
		t.Fatal("failed sample advertised a rate")
	}
}

func TestConnectionProxyAuth(t *testing.T) {
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="private-value"`)
		http.Error(w, "private-value", http.StatusProxyAuthRequired)
	}))
	defer p.Close()
	cfg := defaultSettings()
	cfg.Mode, cfg.Proxy, cfg.Token = transport.Custom, p.URL, "github_pat_private"
	n, err := connect(cfg, nil)
	must(t, err)
	defer n.client.CloseIdleConnections()
	report := n.checkConnection(t.Context())
	for _, text := range []string{report.anonymous, report.token} {
		if !strings.Contains(text, "HTTP 407：代理认证失败") || strings.Contains(text, "private") || strings.Contains(text, "令牌认证失败") {
			t.Fatalf("wrong proxy diagnosis: %s", text)
		}
	}
}

func TestProbeSafeReasons(t *testing.T) {
	for _, cause := range []error{transport.ErrSOCKSAuth, transport.ErrHTTPProxyAuth} {
		got := probeReason(probeError(fmt.Errorf("private-value: %w", cause)))
		if !strings.Contains(got, "代理认证失败") || strings.Contains(got, "private-value") {
			t.Fatalf("unsafe or missing proxy diagnosis: %s", got)
		}
	}
	if got := probeReason(probeError(fmt.Errorf("private-value: %w: %w", errProxyTLS, io.EOF))); !strings.Contains(got, "TLS") || strings.Contains(got, "private-value") {
		t.Fatal(got)
	}
	if got := probeReason(probeError(fmt.Errorf("raw.githubusercontent.com：%w", io.EOF))); !strings.Contains(got, "EOF") {
		t.Fatal("lost original connection failure:", got)
	}
	for _, reason := range []string{
		"Get https://private-value@example.invalid/file?token=private-value: failed",
		"GitHub API 限额已用完，12:34 恢复 https://example.invalid/?token=private-value",
		"example.invalid HTTP 403，Retry-After: https://example.invalid/?token=private-value",
	} {
		if strings.Contains(probeReason(reason), "private-value") {
			t.Fatal("historical error exposed credentials")
		}
	}
}
