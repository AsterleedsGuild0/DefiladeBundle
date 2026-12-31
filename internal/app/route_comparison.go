package app

import (
	"context"
	"errors"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"net/http"
	"strings"
	"sync"
	"time"
)

func newComparisonDirect(timeoutSeconds int) (*network, error) {
	// Only the timeout is shared. In particular, never inherit proxy credentials,
	// environment proxy lookup, a token, or the configured connection pool.
	direct, err := connect(transport.Settings{Mode: transport.Direct, Strategy: transport.Only, TimeoutSeconds: timeoutSeconds}, nil)
	if err != nil {
		return nil, err
	}
	redirect := direct.client.CheckRedirect
	direct.client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		// Consent to bypass the proxy covers GitHub release downloads only.
		host := strings.ToLower(r.URL.Hostname())
		if host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com") {
			return http.ErrUseLastResponse
		}
		return redirect(r, via)
	}
	return direct, nil
}

func (a *desktop) compareOfficial(ctx context.Context, n *network) (func(), string, error) {
	direct, err := newComparisonDirect(n.cfg.TimeoutSeconds)
	if err != nil {
		return nil, "", err
	}
	defer direct.client.CloseIdleConnections()
	return a.compareOfficialRoutes(ctx, n, direct)
}

func (a *desktop) compareOfficialRoutes(ctx context.Context, configured, direct *network) (func(), string, error) {
	// Resolve and validate the public sample once, on the saved connection.
	asset, err := configured.latest(ctx, official[0])
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err != nil {
		return nil, "", errors.New("无法准备官方附件：" + probeError(err))
	}
	probe := func(n *network) transport.Measurement {
		m := n.probe(ctx, transport.Endpoint{Name: transport.Only, Release: true}, asset, "release")
		m.At = time.Now()
		return m
	}
	result := &transport.RouteComparison{}
	var wg sync.WaitGroup
	wg.Go(func() { result.Direct = probe(direct) })
	result.Configured = probe(configured)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	return func() {
		c := a.cfg
		c.Comparison = result
		if !a.save(c) {
			a.record("官方直连对照", "失败", "对照结果保存失败，仍显示上次结果")
			return
		}
		a.probeRevision.Set(a.probeRevision.Peek() + 1)
		level := "成功"
		switch {
		case result.Configured.Err != "" && result.Direct.Err != "":
			level = "失败"
		case result.Configured.Err != "" || result.Direct.Err != "":
			level = "提示"
		}
		summary := func(m transport.Measurement) string {
			if m.Err != "" {
				return m.Err
			}
			return fmt.Sprintf("%d 毫秒", m.MS)
		}
		a.record("官方直连对照", level, "官方附件 · 当前设置："+summary(result.Configured)+" · 无代理直连："+summary(result.Direct))
	}, "", nil
}
