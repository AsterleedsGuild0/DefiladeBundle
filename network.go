package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const only = "仅官方"
const first = "官方优先"
const mirrorsFirst = "镜像优先"
const automatic = "自动选择"

type endpoint struct {
	Address  string
	Disabled bool
	Kind     string
	Latency  int64
}
type settings struct {
	Game, Mode, Proxy, User, Strategy string
	Password                          string `json:"-"`
	Sources, Mirrors                  []endpoint
}
type network struct {
	cfg      settings
	client   *http.Client
	progress func(string, float64)
	blocked  map[string]bool
}

func connect(c settings, progress func(string, float64)) (*network, error) {
	client, e := httpClient(c)
	if e != nil {
		return nil, e
	}
	return &network{cfg: c, client: client, progress: progress, blocked: map[string]bool{}}, nil
}
func secureURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}
func mirrorURL(pattern, raw string) string {
	return strings.ReplaceAll(strings.ReplaceAll(pattern, "{encodedUrl}", url.QueryEscape(raw)), "{url}", raw)
}
func validMirror(p string) bool {
	a, err := url.Parse(p)
	return err == nil && secureURL(p) && !strings.ContainsAny(a.Host, "{}") && strings.Count(p, "{url}")+strings.Count(p, "{encodedUrl}") == 1
}
func (n *network) routes(raw, kind string) []endpoint {
	official := endpoint{Address: raw}
	u, _ := url.Parse(raw)
	if n.cfg.Strategy == only || u == nil || u.Host != "github.com" && u.Host != "raw.githubusercontent.com" || u.RawQuery != "" {
		return []endpoint{official}
	}
	var list []endpoint
	for _, m := range n.cfg.Mirrors {
		if !m.Disabled && !n.blocked[m.Address] && validMirror(m.Address) && (m.Kind == kind || m.Kind == "全部") {
			list = append(list, m)
		}
	}
	if n.cfg.Strategy == automatic {
		slices.SortStableFunc(list, func(a, b endpoint) int {
			if a.Latency == b.Latency {
				return 0
			}
			if a.Latency > 0 && (b.Latency == 0 || a.Latency < b.Latency) {
				return -1
			}
			return 1
		})
	}
	if n.cfg.Strategy == first {
		return append([]endpoint{official}, list...)
	}
	return append(list, official)
}
func (n *network) get(ctx context.Context, addr string, headers http.Header) (*http.Response, error) {
	if !secureURL(addr) {
		return nil, errors.New("只允许无凭据的 HTTPS 地址")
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
		var ue *url.Error
		if errors.As(e, &ue) {
			e = ue.Err
		}
		return nil, fmt.Errorf("%s：%w", req.URL.Hostname(), e)
	}
	if r.StatusCode != 200 && r.StatusCode != 304 && r.StatusCode != 206 {
		r.Body.Close()
		return nil, fmt.Errorf("%s HTTP %d，Retry-After: %s", req.URL.Host, r.StatusCode, r.Header.Get("Retry-After"))
	}
	return r, nil
}

type cached struct {
	ETag string
	Body json.RawMessage
	At   time.Time
}

func (n *network) metadata(ctx context.Context, addr string) ([]byte, error) {
	path := filepath.Join(dataDir, "cache", digest([]byte(addr))+".json")
	var prev cached
	h := http.Header{}
	if loadJSON(path, &prev) == nil && prev.ETag != "" {
		h.Set("If-None-Match", prev.ETag)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	r, e := n.get(ctx, addr, h)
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
	dst := filepath.Join(dataDir, "cache", strings.ToLower(a.Hash))
	if h, e := hashFile(dst); e == nil && strings.EqualFold(h, a.Hash) {
		return dst, nil
	}
	if e := os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return "", e
	}
	var errs []error
	for _, m := range n.routes(a.URL, kind) {
		addr := mirrorURL(m.Address, a.URL)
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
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
	u, _ := url.Parse(addr)
	timer := time.AfterFunc(20*time.Second, cancel)
	defer timer.Stop()
	for {
		count, err := r.Body.Read(buf)
		if count > 0 {
			timer.Reset(20 * time.Second)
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
				n.progress("下载 "+a.Name+" · "+u.Hostname(), progress)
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
func (n *network) probe(ctx context.Context, m endpoint, kind string) (int64, error) {
	d, _ := parseLoader(baseline)
	p := "dfl/RELEASE"
	a := candidate{URL: "https://raw.githubusercontent.com/" + loaderRepo + "/" + d.Commit + "/packages/core/files/" + p, Hash: d.Files[p]}
	if kind == "release" {
		var e error
		a, e = n.latest(ctx, official[0])
		if e != nil {
			return 0, e
		}
	}
	addr := a.URL
	if m.Address != "" {
		addr = mirrorURL(m.Address, addr)
	}
	start := time.Now()
	r, e := n.get(ctx, addr, nil)
	if e != nil {
		return 0, e
	}
	defer r.Body.Close()
	h := sha256.New()
	count, e := io.Copy(h, io.LimitReader(r.Body, limit+1))
	if e != nil {
		return 0, e
	}
	if count > limit || !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), a.Hash) {
		return 0, badHash
	}
	return max(1, time.Since(start).Milliseconds()), nil
}
func (n *network) testNetwork(ctx context.Context) string {
	var result []string
	for _, m := range append([]endpoint{{Kind: "全部"}}, n.cfg.Mirrors...) {
		if m.Disabled {
			continue
		}
		name := "官方"
		if m.Address != "" {
			u, _ := url.Parse(m.Address)
			name = u.Host
		}
		for _, kind := range []string{"raw", "release"} {
			if m.Kind != kind && m.Kind != "全部" {
				continue
			}
			ms, e := n.probe(ctx, m, kind)
			msg := strconv.FormatInt(ms, 10) + " ms"
			if e != nil {
				msg = e.Error()
			}
			result = append(result, name+" "+kind+"："+msg)
		}
	}
	return strings.Join(result, "\n")
}
