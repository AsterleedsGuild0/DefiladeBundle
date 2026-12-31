package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

type network struct {
	catalog   *directory
	associate func(item) bool
	cfg       transport.Settings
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

func connect(c transport.Settings, progress func(string, float64)) (*network, error) {
	client, e := transport.HTTPClient(c)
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

func normalize(c *transport.Settings) {
	c.TimeoutSeconds = int(c.Timeout() / time.Second)
	if c.NetworkVersion == 0 {
		if c.Mode != transport.Custom {
			c.Mode = transport.Direct
		}
		c.Strategy = transport.Only
		c.NetworkVersion = 1
	}
	c.Mirrors, _ = transport.ParseMirrors(transport.BuiltinMirrors)
	if c.Strategy != transport.Only {
		if b, e := os.ReadFile(filepath.Join(platform.DataDir, "mirrors.json")); e == nil {
			if list, e := transport.ParseMirrors(b); e == nil {
				c.Mirrors = list
			}
		}
	}
	if !slices.Contains(options(*c), c.Strategy) {
		c.Strategy = transport.Only
	}
}
func options(c transport.Settings) []string {
	names := []string{transport.Only, transport.Automatic, transport.First}
	for _, m := range c.Mirrors {
		names = append(names, m.Name)
	}
	return names
}
func routeName(strategy string) string {
	if strategy == "" {
		return transport.Only
	}
	return strategy
}
func (n *network) routes(raw, kind string) []transport.Endpoint {
	origin := transport.Endpoint{Name: transport.Only}
	u, e := url.Parse(raw)
	strategy := n.cfg.Strategy
	if strategy == transport.Only || strategy == "" || e != nil || u.Host != "github.com" && u.Host != "raw.githubusercontent.com" || u.RawQuery != "" {
		return []transport.Endpoint{origin}
	}
	list := []transport.Endpoint{origin}
	for _, m := range n.cfg.Mirrors {
		if n.blocked[m.Address] || kind == "raw" && !m.Raw || kind == "release" && !m.Release {
			continue
		}
		if strategy == m.Name {
			return []transport.Endpoint{m, origin}
		}
		if strategy == transport.Automatic || strategy == transport.First {
			list = append(list, m)
		}
	}
	if strategy == transport.Automatic {
		rank := func(m transport.Endpoint) int64 {
			v := n.cfg.Timings[m.Name+"/"+kind].MS
			if v <= 0 {
				return 1 << 50
			}
			return v
		}
		slices.SortStableFunc(list, func(a, b transport.Endpoint) int { return int(rank(a) - rank(b)) })
	}
	return list
}
func (n *network) get(ctx context.Context, addr string, headers http.Header) (*http.Response, error) {
	return n.request(ctx, n.client, addr, headers)
}

func (n *network) request(ctx context.Context, client *http.Client, addr string, headers http.Header) (*http.Response, error) {
	if !transport.SecureURL(addr) {
		return nil, errors.New("只允许无凭据的 HTTPS 地址")
	}
	api := strings.HasPrefix(addr, githubAPI)
	if api {
		if n.quota != nil && (n.quota.secondary || n.quota.token == (headers.Get("Authorization") != "")) {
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
	req.Header.Set("User-Agent", platform.Manager+"/"+version)
	r, e := n.send(ctx, client, req)
	if e != nil {
		return nil, e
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

func (n *network) send(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	var handshake atomic.Bool
	if n.cfg.Mode == transport.Custom {
		trace := &httptrace.ClientTrace{
			TLSHandshakeStart: func() { handshake.Store(true) },
			TLSHandshakeDone:  func(_ tls.ConnectionState, err error) { handshake.Store(err != nil) },
		}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	}
	r, e := client.Do(req)
	if e != nil {
		host := req.URL.Hostname()
		var ue *url.Error
		if errors.As(e, &ue) {
			if target, err := url.Parse(ue.URL); err == nil && target.Hostname() != "" {
				host = target.Hostname()
			}
			e = ue.Err
		}
		if ctx.Err() != nil {
			e = context.Cause(ctx)
		}
		if errors.Is(e, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s：等待响应超时（%w），可在网络设置中增加请求超时", host, context.DeadlineExceeded)
		}
		if handshake.Load() && (errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF)) {
			return nil, fmt.Errorf("%s：%w", host, errProxyTLS)
		}
		if errors.Is(e, context.Canceled) {
			return nil, context.Canceled
		}
		return nil, fmt.Errorf("%s：%w", host, requestFailure(probeError(e)))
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
	return filepath.Join(platform.DataDir, "cache", storage.Digest([]byte(addr))+".json")
}
func (n *network) metadata(ctx context.Context, addr string) ([]byte, error) {
	path := cacheFile(addr)
	var prev cached
	h := http.Header{}
	if storage.LoadJSON(path, &prev) == nil && prev.ETag != "" {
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
		_ = storage.SaveJSON(path, cached{tag, b, time.Now()})
	}
	return b, nil
}

var badHash = errors.New("长度或 SHA256 不匹配")

func (n *network) download(ctx context.Context, a candidate, kind string) (string, error) {
	if !storage.ValidHash(a.Hash) || !transport.SecureURL(a.URL) || a.Size > limit {
		return "", errors.New("缺少可信下载信息")
	}
	if reason := n.catalog.revoked(a.Hash, nil); reason != "" {
		return "", errors.New(reason)
	}
	dst := filepath.Join(platform.DataDir, "cache", strings.ToLower(a.Hash))
	if h, e := storage.HashFile(dst); e == nil && strings.EqualFold(h, a.Hash) {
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
	return n.receive(ctx, addr, dst, a, false)
}

const rangeSize int64 = 256 << 10

func (n *network) receive(ctx context.Context, addr, dst string, a candidate, segmented bool) error {
	temp := dst + "." + storage.Digest([]byte(addr))[:12] + ".part"
	tagPath := temp + ".etag"
	tag, _ := os.ReadFile(tagPath)
	var offset int64
	h := http.Header{"Accept-Encoding": {"identity"}}
	if st, e := os.Stat(temp); e == nil && st.Size() > 0 && st.Size() < a.Size && strings.HasPrefix(string(tag), `"`) {
		offset = st.Size()
		h.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		h.Set("If-Range", string(tag))
	}
	end := a.Size
	setRange := func() {
		end = min(offset+rangeSize, a.Size)
		h.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end-1))
	}
	if segmented {
		setRange()
	}
	// Client.Timeout includes redirects and the entire body. Bound each hop
	// and each blocked read instead, without changing metadata requests.
	client := *n.client
	client.Timeout = 0
	timeout := n.cfg.Timeout()
	downloadCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(timeout, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		timer.Reset(timeout)
		if n.client.CheckRedirect != nil {
			return n.client.CheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("重定向次数过多")
		}
		return nil
	}
	r, e := n.request(downloadCtx, &client, addr, h)
	timer.Stop()
	if e != nil {
		// Some accelerators buffer a complete release asset before sending headers.
		if !segmented && ctx.Err() == nil && errors.Is(e, context.DeadlineExceeded) && a.Size-offset > rangeSize && strings.HasPrefix(a.URL, "https://github.com/") {
			n.progress("等待附件超时，改用分段下载 "+a.Name, -1)
			return n.receive(ctx, addr, dst, a, true)
		}
		if offset > 0 && !errors.Is(e, context.DeadlineExceeded) && !errors.Is(e, context.Canceled) {
			os.Remove(tagPath)
		}
		return e
	}
	defer func() { r.Body.Close() }()
	etag := r.Header.Get("ETag")
	validRange := func() bool {
		return r.StatusCode == http.StatusPartialContent && r.Header.Get("ETag") == etag &&
			r.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", offset, end-1, a.Size)
	}
	if r.StatusCode == http.StatusOK {
		offset, end = 0, a.Size
	} else if !validRange() || offset > 0 && string(tag) != etag || offset == 0 && !segmented {
		os.Remove(tagPath)
		if offset > 0 {
			r.Body.Close()
			return n.receive(ctx, addr, dst, a, segmented)
		}
		return badHash
	}
	flag := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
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
	_ = os.WriteFile(tagPath, []byte(etag), 0600)
	if strings.HasPrefix(etag, `"`) {
		h.Set("If-Range", etag)
	} else {
		h.Del("If-Range")
	}
	buf := make([]byte, 64<<10)
	last := time.Time{}
	start := time.Now()
	initial := offset
	host := r.Request.URL.Hostname()
	for {
		timer.Reset(timeout)
		count, err := r.Body.Read(buf)
		timer.Stop()
		if cause := context.Cause(downloadCtx); cause != nil {
			if errors.Is(cause, context.DeadlineExceeded) {
				return fmt.Errorf("%s：下载停滞超过 %s（%w）", host, timeout, cause)
			}
			return cause
		}
		if count > 0 {
			offset += int64(count)
			if offset > limit || end > 0 && offset > end {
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
				n.progress("下载 "+a.Name+" · "+host+" · "+transport.ByteSize(speed)+"/s", progress)
				last = time.Now()
			}
		}
		if err == io.EOF {
			if end == a.Size {
				break
			}
			if offset != end {
				return badHash
			}
			// Reuse the approved redirect target only for this transfer.
			next := r.Request.URL.String()
			r.Body.Close()
			setRange()
			timer.Reset(timeout)
			part, err := n.request(downloadCtx, &client, next, h)
			timer.Stop()
			if err != nil {
				return err
			}
			r = part
			if !validRange() {
				return badHash
			}
			continue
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

func (n *network) probe(ctx context.Context, m transport.Endpoint, a candidate, kind string) transport.Measurement {
	start := time.Now()
	r, e := n.get(ctx, m.Address+a.URL, http.Header{"Accept-Encoding": {"identity"}})
	if e != nil {
		return transport.Measurement{Err: probeError(e)}
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return transport.Measurement{Err: fmt.Sprintf("HTTP %d", r.StatusCode)}
	}
	size := int64(limit)
	if a.Size > 0 {
		size = min(size, a.Size)
	}
	h := sha256.New()
	count, e := io.Copy(h, io.LimitReader(r.Body, size+1))
	if e != nil {
		return transport.Measurement{Err: probeError(e)}
	}
	if count == 0 || count > size || a.Size > 0 && count != a.Size || !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), a.Hash) {
		return transport.Measurement{Err: badHash.Error()}
	}
	elapsed := time.Since(start)
	result := transport.Measurement{MS: max(1, elapsed.Milliseconds())}
	// Published checksums identify a release even when its size is unknown.
	if kind == "release" {
		result.Bytes = count
		result.ElapsedNS = elapsed.Nanoseconds()
	}
	return result
}
func (n *network) measure(ctx context.Context, all bool) map[string]transport.Measurement {
	n.probeDetail = ""
	d, _ := parseLoader(resources.Baseline)
	raw := candidate{URL: "https://raw.githubusercontent.com/" + loaderRepo + "/" + d.Commit + "/packages/core/files/dfl/RELEASE", Hash: d.Files["dfl/RELEASE"]}
	start := time.Now()
	best, apiErr := n.githubCandidate(ctx, official[0])
	result := map[string]transport.Measurement{"api": {MS: max(1, time.Since(start).Milliseconds())}}
	if apiErr != nil {
		result["api"] = transport.Measurement{Err: probeError(apiErr)}
	}
	asset, err := n.prepareRelease(ctx, official[0], best, apiErr)
	var unavailable transport.Measurement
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
	lines := []transport.Endpoint{{Name: transport.Only, Raw: true, Release: true}}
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
