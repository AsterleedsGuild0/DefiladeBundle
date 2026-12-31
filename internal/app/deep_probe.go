package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"hash"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	deepMinBytes = 256 << 10
	deepMaxBytes = 2 << 20
	deepWindow   = 200 * time.Millisecond
	deepTimeout  = 15 * time.Second
	deepZIP      = "PK\x03\x04"
	deepGZIP     = "\x1f\x8b\x08"
)

func (a *desktop) deepProbe(ctx context.Context, n *network) (func(), string, error) {
	var direct *network
	if proxyEnabled(n.cfg) {
		var err error
		direct, err = newDirectProbe(n.cfg.TimeoutSeconds)
		if err != nil {
			return nil, "", errors.New(probeError(err))
		}
		defer direct.client.CloseIdleConnections()
	}
	return a.deepProbeTargets(ctx, n, direct)
}

// Fetch the sample once through the configured connection. Keep the job's
// existing API authentication and quota handling, but don't trust redirected
// metadata from a third party, even if the redirect drops Authorization.
func (n *network) deepAsset(ctx context.Context) (candidate, error) {
	ctx, cancel := context.WithTimeout(ctx, min(n.cfg.Timeout(), deepTimeout))
	defer cancel()
	configured := n.client
	client := *configured
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if via[0].URL.Host == "api.github.com" {
			if !githubAPIChain(req) {
				return http.ErrUseLastResponse
			}
		} else {
			// SHA256SUMS.txt, including the public release fallback.
			switch req.URL.Host {
			case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			default:
				return http.ErrUseLastResponse
			}
		}
		return configured.CheckRedirect(req, via)
	}
	n.client = &client
	defer func() { n.client = configured }()
	asset, err := n.latest(ctx, managerMod)
	if err != nil {
		return candidate{}, fmt.Errorf("无法获取管理器测速样本：%s", probeError(err))
	}
	if !strings.EqualFold(asset.URL, "https://github.com/"+project+"/releases/download/"+asset.Version+"/"+asset.Name) {
		return candidate{}, errors.New("管理器测速样本地址无效")
	}
	// The release-page fallback supplies a verified checksum but no size.
	// Ask the origin, never a mirror, before validating Content-Range.
	if asset.Size == 0 {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, asset.URL, nil)
		if err != nil {
			return candidate{}, errors.New("管理器测速样本地址无效")
		}
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := client.Do(req)
		if err != nil {
			return candidate{}, fmt.Errorf("无法查询管理器测速样本大小：%s", probeError(err))
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return candidate{}, fmt.Errorf("无法查询管理器测速样本大小：HTTP %d", resp.StatusCode)
		}
		asset.Size = resp.ContentLength
	}
	if asset.Size < int64(len(deepZIP)) || asset.Size > limit {
		return candidate{}, errors.New("管理器测速样本大小无效")
	}
	return asset, nil
}

func (a *desktop) deepProbeTargets(ctx context.Context, n, direct *network) (func(), string, error) {
	n.progress("深度测速 · 获取管理器发布信息", -1)
	asset, err := n.deepAsset(ctx)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err != nil {
		return nil, "", err
	}
	// Serial requests keep the routes from competing for bandwidth.
	results := make(map[string]transport.Measurement)
	buf := make([]byte, min(asset.Size, 32<<10))
	var failures []string
	probe := func(client *network, key, label, prefix string) {
		if ctx.Err() != nil {
			return
		}
		n.progress("深度测速 · "+label, -1)
		v, err := client.deepRange(ctx, prefix+asset.URL, asset, buf)
		if err != nil {
			v = transport.Measurement{Err: probeError(err)}
			failures = append(failures, label+"："+v.Err)
		}
		v.At = time.Now()
		results[key] = v
	}
	probe(n, transport.Only, officialLabel(n.cfg), "")
	if direct != nil {
		probe(direct, transport.OfficialDirect, transport.OfficialDirect, "")
	}
	for i, m := range n.cfg.Mirrors {
		if m.Release && !m.Disabled {
			probe(n, m.Name, probeMirrorLabel(m.Name, i), m.Address)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	level, summary := probeSummary(results)
	summary = "深度" + summary
	if len(failures) != 0 {
		summary = probeFailureSummary(failures) + " · " + summary
	}
	return func() {
		c := a.cfg
		c.Deep = results
		if !a.save(c) {
			a.record("深度测速", "失败", "测速结果保存失败，仍显示上次结果")
			return
		}
		a.probeRevision.Set(a.probeRevision.Peek() + 1)
		a.record("深度测速", level, summary)
	}, "", nil
}

func (n *network) deepRange(ctx context.Context, addr string, asset candidate, buf []byte) (transport.Measurement, error) {
	ctx, cancel := context.WithTimeout(ctx, min(n.cfg.Timeout(), deepTimeout))
	defer cancel()
	end := min(asset.Size, deepMaxBytes) - 1
	h := http.Header{"Accept-Encoding": {"identity"}, "Range": {fmt.Sprintf("bytes=0-%d", end)}}
	start := time.Now()
	r, err := n.get(ctx, addr, h)
	if err != nil {
		return transport.Measurement{}, err
	}
	defer r.Body.Close()
	enc := r.Header.Values("Content-Encoding")
	if r.Uncompressed || len(enc) > 1 || len(enc) == 1 && !strings.EqualFold(enc[0], "identity") {
		return transport.Measurement{}, requestFailure("附件响应编码异常")
	}
	kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if strings.EqualFold(kind, "text/html") || strings.EqualFold(kind, "application/xhtml+xml") {
		return transport.Measurement{}, requestFailure("附件格式与发布包不符")
	}
	length := asset.Size
	ranges := r.Header.Values("Content-Range")
	switch r.StatusCode {
	case http.StatusPartialContent:
		if len(ranges) != 1 || !strings.EqualFold(ranges[0], fmt.Sprintf("bytes 0-%d/%d", end, asset.Size)) {
			return transport.Measurement{}, requestFailure("附件分段范围不符")
		}
		length = end + 1
	case http.StatusOK: // Range ignored: still bound the body locally.
		if len(ranges) != 0 {
			return transport.Measurement{}, requestFailure("附件分段范围不符")
		}
	default:
		return transport.Measurement{}, fmt.Errorf("HTTP %d", r.StatusCode)
	}
	if r.ContentLength >= 0 && r.ContentLength != length {
		return transport.Measurement{}, badHash
	}
	v, err := readDeepSample(ctx, r.Body, buf, asset, length)
	if err != nil {
		return transport.Measurement{}, err
	}
	elapsed := time.Since(start)
	v.ElapsedNS, v.MS = max(1, elapsed.Nanoseconds()), max(1, elapsed.Milliseconds())
	return v, nil
}

// A prefix is only a speed sample, never a verified download. Hash only
// when the entire archive could fit; never read past the application cap.
func readDeepSample(ctx context.Context, body io.Reader, buf []byte, asset candidate, length int64) (transport.Measurement, error) {
	var v transport.Measurement
	var window transport.BodyWindow
	var digest hash.Hash
	magic := deepZIP
	if strings.HasSuffix(asset.Name, ".tar.gz") {
		magic = deepGZIP
	}
	if asset.Size <= deepMaxBytes {
		digest = sha256.New()
	}
	for v.Bytes < deepMaxBytes {
		n, err := body.Read(buf[:min(int64(len(buf)), deepMaxBytes-v.Bytes)])
		if ctx.Err() != nil {
			return transport.Measurement{}, ctx.Err()
		}
		if n > 0 {
			window.Add(n, time.Now())
			if v.Bytes < int64(len(magic)) {
				left := magic[v.Bytes:]
				k := min(n, len(left))
				if string(buf[:k]) != left[:k] {
					return transport.Measurement{}, requestFailure("附件格式与发布包不符")
				}
			}
			v.Bytes += int64(n)
			if v.Bytes > length {
				return transport.Measurement{}, badHash
			}
			if digest != nil {
				digest.Write(buf[:n])
			}
			window.Apply(&v.Phases)
		}
		if err == io.EOF {
			if v.Bytes != length {
				return transport.Measurement{}, badHash
			}
			break
		}
		if err != nil {
			return transport.Measurement{}, err
		}
		if v.Bytes < length && v.Bytes >= deepMinBytes && v.Phases.BodyNS >= int64(deepWindow) {
			break
		}
	}
	if v.Bytes == asset.Size && !strings.EqualFold(fmt.Sprintf("%x", digest.Sum(nil)), asset.Hash) {
		return transport.Measurement{}, badHash
	}
	return v, nil
}
