package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const only = "GitHub 官方"
const first = "官方优先"
const automatic = "自动选择"

//go:embed mirrors.json
var builtinMirrors []byte

type endpoint struct {
	Consent      string `json:",omitempty"`
	Address      string
	Disabled     bool
	Name         string
	Raw, Release bool
}
type settings struct {
	Game, Mode, Proxy, User, Strategy string
	Password                          string `json:"-"`
	Token                             string `json:"-"`
	Sources                           []endpoint
	RegistryDisabled                  bool
	Mirrors                           []endpoint `json:"-"`
	Theme                             string
	CheckUpdates                      bool
	NetworkVersion                    int
	TimeoutSeconds                    int
	Timings                           map[string]measurement
}

func (c settings) secretKey() string { return "proxy-" + digest([]byte(c.Proxy+"\x00"+c.User)) }

type network struct {
	catalog   *directory
	associate func(item) bool
	cfg       settings
	client    *http.Client
	progress  func(string, float64)
	blocked   map[string]bool
	usage     apiQuotas

	tokenNotice    string
	repoDenied     map[string]string
	quota          *quotaError
	anonymousQuota *quotaError
	probeDetail    string

	fallbackUsed, fallbackFailed bool
}

func connect(c settings, progress func(string, float64)) (*network, error) {
	client, e := httpClient(c)
	if e != nil {
		return nil, e
	}
	// net/http may forward Authorization to subdomains and other ports.
	redirect := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if !githubAPIChain(r) {
			r.Header.Del("Authorization")
		}
		return redirect(r, via)
	}
	return &network{cfg: c, client: client, progress: progress, blocked: map[string]bool{}, tokenNotice: tokenIssue(c.Token)}, nil
}
func secureURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}
func parseMirrors(b []byte) ([]endpoint, error) {
	var list struct {
		Mirrors []struct {
			Name, Prefix string
			Release, Raw bool
		}
	}
	if json.Unmarshal(b, &list) != nil || len(list.Mirrors) < 1 || len(list.Mirrors) > 12 {
		return nil, errors.New("镜像清单无效")
	}
	seen := map[string]bool{only: true, first: true, automatic: true}
	var out []endpoint
	for _, m := range list.Mirrors {
		u, e := url.Parse(m.Prefix)
		if e != nil || !secureURL(m.Prefix) || u.RawQuery != "" || u.Path != "/" || m.Name == "" || seen[m.Name] || (!m.Release && !m.Raw) {
			return nil, errors.New("镜像地址或名称无效")
		}
		seen[m.Name] = true
		out = append(out, endpoint{Name: m.Name, Address: m.Prefix, Raw: m.Raw, Release: m.Release})
	}
	return out, nil
}

const defaultTimeout = 10

func (c settings) timeout() time.Duration {
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 600 {
		return defaultTimeout * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}
func normalize(c *settings) {
	c.TimeoutSeconds = int(c.timeout() / time.Second)
	if c.NetworkVersion == 0 {
		if c.Mode != custom {
			c.Mode = direct
		}
		c.Strategy = only
		c.NetworkVersion = 1
	}
	c.Mirrors, _ = parseMirrors(builtinMirrors)
	if c.Strategy != only {
		if b, e := os.ReadFile(filepath.Join(dataDir, "mirrors.json")); e == nil {
			if list, e := parseMirrors(b); e == nil {
				c.Mirrors = list
			}
		}
	}
	if !slices.Contains(options(*c), c.Strategy) {
		c.Strategy = only
	}
}
func options(c settings) []string {
	names := []string{only, automatic, first}
	for _, m := range c.Mirrors {
		names = append(names, m.Name)
	}
	return names
}
func routeName(strategy string) string {
	if strategy == "" {
		return only
	}
	return strategy
}
func (n *network) routes(raw, kind string) []endpoint {
	origin := endpoint{Name: only}
	u, e := url.Parse(raw)
	strategy := n.cfg.Strategy
	if strategy == only || strategy == "" || e != nil || u.Host != "github.com" && u.Host != "raw.githubusercontent.com" || u.RawQuery != "" {
		return []endpoint{origin}
	}
	list := []endpoint{origin}
	for _, m := range n.cfg.Mirrors {
		if n.blocked[m.Address] || kind == "raw" && !m.Raw || kind == "release" && !m.Release {
			continue
		}
		if strategy == m.Name {
			return []endpoint{m, origin}
		}
		if strategy == automatic || strategy == first {
			list = append(list, m)
		}
	}
	if strategy == automatic {
		rank := func(m endpoint) int64 {
			v := n.cfg.Timings[m.Name+"/"+kind].MS
			if v <= 0 {
				return 1 << 50
			}
			return v
		}
		slices.SortStableFunc(list, func(a, b endpoint) int { return int(rank(a) - rank(b)) })
	}
	return list
}
func (n *network) get(ctx context.Context, addr string, headers http.Header) (*http.Response, error) {
	if !secureURL(addr) {
		return nil, errors.New("只允许无凭据的 HTTPS 地址")
	}
	api := strings.HasPrefix(addr, githubAPI)
	if api {
		if n.quota != nil {
			return nil, n.quota
		}
		if n.anonymousQuota != nil && headers.Get("Authorization") == "" {
			return nil, n.anonymousQuota
		}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if e != nil {
		return nil, errors.New("地址错误")
	}
	for k, v := range headers {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", manager+"/"+version)
	r, e := n.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(e, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, requestFailure(probeError(e))
	}
	if api {
		n.observeQuota(r)
	}
	if r.StatusCode != 200 && r.StatusCode != 304 && r.StatusCode != 206 {
		defer r.Body.Close()
		if api && githubAPIChain(r.Request) {
			token := r.Request.Header.Get("Authorization") != ""
			e = n.refused(r, token)
			var q *quotaError
			if !errors.As(e, &q) {
				n.probeDetail = e.Error()
			} else if !token && !q.secondary && n.cfg.Token != "" && tokenIssue(n.cfg.Token) == "" {
				// A repository's anonymous fallback does not spend the token's quota.
				n.anonymousQuota = q
			} else {
				n.quota = q
			}
			return nil, e
		}
		return nil, fmt.Errorf("%s HTTP %d", req.URL.Hostname(), r.StatusCode)
	}
	return r, nil
}

func githubRepo(path string) string {
	path, ok := strings.CutPrefix(path, "/repos/")
	if !ok {
		return ""
	}
	owner, rest, ok := strings.Cut(path, "/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	repo := path[:len(owner)+1+len(name)]
	if !repoPattern.MatchString(repo) {
		return ""
	}
	return repo
}

type cached struct {
	ETag string
	Body json.RawMessage
	At   time.Time
}

func cacheFile(addr string) string {
	return filepath.Join(dataDir, "cache", digest([]byte(addr))+".json")
}
func (n *network) metadata(ctx context.Context, addr string) ([]byte, error) {
	path := cacheFile(addr)
	var prev cached
	h := http.Header{}
	if loadJSON(path, &prev) == nil && prev.ETag != "" {
		h.Set("If-None-Match", prev.ETag)
	}
	var repo string
	if strings.HasPrefix(addr, githubAPI) && n.cfg.Token != "" && n.tokenNotice == "" {
		path, _, _ := strings.Cut(addr[len(githubAPI)-1:], "?")
		repo = strings.ToLower(githubRepo(path))
		if n.repoDenied[repo] == "" {
			h.Set("Authorization", "Bearer "+n.cfg.Token)
		}
	}
	r, e := n.get(ctx, addr, h)
	if h.Get("Authorization") != "" && (errors.Is(e, authFailed) || repo != "" && errors.Is(e, accessDenied)) {
		reason := e.Error()
		if errors.Is(e, authFailed) {
			n.tokenNotice = reason
		} else {
			if n.repoDenied == nil {
				n.repoDenied = make(map[string]string)
			}
			n.repoDenied[repo] = reason
		}
		n.probeDetail = ""
		h.Del("Authorization")
		r, e = n.get(ctx, addr, h)
		if e != nil {
			e = fmt.Errorf("%s；匿名请求失败：%w", reason, e)
		}
	}
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode == 304 && prev.ETag != "" {
		return prev.Body, nil
	}
	if r.StatusCode != 200 {
		return nil, errors.New("元数据响应异常")
	}
	b, e := readLimit(r.Body, 8<<20)
	if e != nil {
		return nil, e
	}
	if tag := r.Header.Get("ETag"); tag != "" && json.Valid(b) {
		_ = saveJSON(path, cached{tag, b, time.Now()})
	}
	return b, nil
}

var badHash = errors.New("长度或 SHA256 不匹配")

func (n *network) download(ctx context.Context, a candidate, kind string) (string, error) {
	if !validHash(a.Hash) || !secureURL(a.URL) || a.Size > limit {
		return "", errors.New("缺少可信下载信息")
	}
	if reason := n.catalog.revoked(a.Hash, nil); reason != "" {
		return "", errors.New(reason)
	}
	dst := filepath.Join(dataDir, "cache", strings.ToLower(a.Hash))
	if h, e := hashFile(dst); e == nil && strings.EqualFold(h, a.Hash) {
		if st, err := os.Stat(dst); err != nil || a.Size > 0 && st.Size() != a.Size {
			return "", badHash
		}
		return dst, nil
	}
	if e := os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return "", e
	}
	var errs []error
	for _, m := range n.routes(a.URL, kind) {
		addr := m.Address + a.URL
		if e := n.transfer(ctx, addr, dst, a); e == nil {
			return dst, nil
		} else {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(e, badHash) {
				n.blocked[m.Address] = true
			}
			errs = append(errs, e)
		}
	}
	return "", errors.Join(errs...)
}
func (n *network) transfer(ctx context.Context, addr, dst string, a candidate) error {
	temp := dst + "." + digest([]byte(addr))[:12] + ".part"
	tagPath := temp + ".etag"
	tag, _ := os.ReadFile(tagPath)
	var offset int64
	h := http.Header{"Accept-Encoding": {"identity"}}
	if st, e := os.Stat(temp); e == nil && st.Size() > 0 && st.Size() < a.Size && strings.HasPrefix(string(tag), `"`) {
		offset = st.Size()
		h.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		h.Set("If-Range", string(tag))
	}
	r, e := n.get(ctx, addr, h)
	if e != nil {
		if offset > 0 {
			os.Remove(tagPath)
		}
		return e
	}
	defer r.Body.Close()
	flag := os.O_CREATE | os.O_WRONLY
	if r.StatusCode == 206 && offset > 0 && string(tag) == r.Header.Get("ETag") && r.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", offset, a.Size-1, a.Size) {
		flag |= os.O_APPEND
	} else if r.StatusCode == 200 {
		flag |= os.O_TRUNC
		offset = 0
	} else {
		os.Remove(tagPath)
		if offset > 0 {
			return n.transfer(ctx, addr, dst, a)
		}
		return badHash
	}
	hash := sha256.New()
	if offset > 0 {
		old, e := os.Open(temp)
		if e != nil {
			return e
		}
		_, e = io.Copy(hash, old)
		old.Close()
		if e != nil {
			return e
		}
	}
	f, e := os.OpenFile(temp, flag, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	_ = os.WriteFile(tagPath, []byte(r.Header.Get("ETag")), 0600)
	buf := make([]byte, 64<<10)
	last := time.Time{}
	start := time.Now()
	initial := offset
	u, _ := url.Parse(addr)
	for {
		count, err := r.Body.Read(buf)
		if count > 0 {
			offset += int64(count)
			if offset > limit || a.Size > 0 && offset > a.Size {
				return badHash
			}
			if _, e = f.Write(buf[:count]); e != nil {
				return e
			}
			hash.Write(buf[:count])
			if time.Since(last) > 100*time.Millisecond {
				progress := -1.0
				if a.Size > 0 {
					progress = float64(offset) / float64(a.Size)
				}
				speed := int64(float64(offset-initial) / max(time.Since(start).Seconds(), 0.01))
				n.progress("下载 "+a.Name+" · "+u.Hostname()+" · "+byteSize(speed)+"/s", progress)
				last = time.Now()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if e = f.Close(); e != nil {
		return e
	}
	os.Remove(tagPath)
	if a.Size > 0 && offset != a.Size || !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), a.Hash) {
		os.Remove(temp)
		return badHash
	}
	return os.Rename(temp, dst)
}

type measurement struct {
	MS        int64
	Err       string
	Bytes     int64 `json:",omitempty"`
	ElapsedNS int64 `json:",omitempty"`
}

func (n *network) probe(ctx context.Context, m endpoint, a candidate, kind string) measurement {
	start := time.Now()
	r, e := n.get(ctx, m.Address+a.URL, http.Header{"Accept-Encoding": {"identity"}})
	if e != nil {
		return measurement{Err: probeError(e)}
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return measurement{Err: fmt.Sprintf("HTTP %d", r.StatusCode)}
	}
	size := int64(limit)
	if a.Size > 0 {
		size = min(size, a.Size)
	}
	h := sha256.New()
	count, e := io.Copy(h, io.LimitReader(r.Body, size+1))
	if e != nil {
		return measurement{Err: probeError(e)}
	}
	if count == 0 || count > size || a.Size > 0 && count != a.Size || !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), a.Hash) {
		return measurement{Err: badHash.Error()}
	}
	elapsed := time.Since(start)
	result := measurement{MS: max(1, elapsed.Milliseconds())}
	// Published checksums identify a release even when its size is unknown.
	if kind == "release" {
		result.Bytes = count
		result.ElapsedNS = elapsed.Nanoseconds()
	}
	return result
}
func (n *network) measure(ctx context.Context, all bool) map[string]measurement {
	n.probeDetail = ""
	d, _ := parseLoader(baseline)
	raw := candidate{URL: "https://raw.githubusercontent.com/" + loaderRepo + "/" + d.Commit + "/packages/core/files/dfl/RELEASE", Hash: d.Files["dfl/RELEASE"]}
	start := time.Now()
	best, apiErr := n.githubCandidate(ctx, official[0])
	result := map[string]measurement{"api": {MS: max(1, time.Since(start).Milliseconds())}}
	if apiErr != nil {
		result["api"] = measurement{Err: probeError(apiErr)}
	}
	asset, err := n.prepareRelease(ctx, official[0], best, apiErr)
	var unavailable measurement
	if err != nil {
		var q *quotaError
		switch {
		case errors.As(err, &q):
			unavailable.Err = fallbackUnavailable
		case apiErr != nil && !errors.As(apiErr, &q):
			unavailable.Err = "官方 API 不可用"
		default:
			unavailable.Err = probeError(err)
		}
	}
	lines := []endpoint{{Name: only, Raw: true, Release: true}}
	if all {
		lines = append(lines, n.cfg.Mirrors...)
	}
	for _, m := range lines {
		for _, kind := range []string{"release", "raw"} {
			if ctx.Err() != nil {
				return result
			}
			if kind == "raw" && !m.Raw || kind == "release" && !m.Release {
				continue
			}
			n.progress("测速 · "+m.Name+" / "+kind, -1)
			file := raw
			key := m.Name + "/" + kind
			if kind == "release" {
				if err != nil {
					result[key] = unavailable
					continue
				}
				file = asset
			}
			result[key] = n.probe(ctx, m, file, kind)
		}
	}
	return result
}
