package app

import (
	"context"
	"strings"
	"time"

	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
)

func (n *network) transferRoute(ctx context.Context, route transport.Endpoint, kind, dst string, a candidate) error {
	addr := route.Address + a.URL
	if kind != "release" || !strings.HasPrefix(a.URL, "https://github.com/") || probeMirrorLabel(route.Name, 0) != route.Name {
		return n.transfer(ctx, addr, dst, a)
	}
	var sample transport.Measurement
	start := time.Now()
	if err := n.receive(ctx, addr, dst, a, false, &sample); err != nil {
		return err
	}
	if sample.Bytes == 0 || ctx.Err() != nil {
		return nil
	}
	sample.At = time.Now()
	elapsed := sample.At.Sub(start)
	sample.MS = max(1, elapsed.Milliseconds())
	sample.ElapsedNS = elapsed.Nanoseconds()

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.downloads == nil {
		n.downloads = make(map[string]transport.Measurement)
	}
	if !sample.At.Before(n.downloads[route.Name].At) {
		n.downloads[route.Name] = sample
	}
	return nil
}

// Hand ownership of this job's verified results to the UI thread.
func (n *network) takeDownloads() map[string]transport.Measurement {
	n.mu.Lock()
	defer n.mu.Unlock()
	results := n.downloads
	n.downloads = nil
	return results
}

func (a *desktop) mergeDownloads(results map[string]transport.Measurement) {
	if len(results) == 0 {
		return
	}
	c := a.cfg
	for route, previous := range c.Downloads {
		if _, updated := results[route]; !updated {
			results[route] = previous
		}
	}
	c.Downloads = results
	if a.save(c) {
		a.probeRevision.Set(a.probeRevision.Peek() + 1)
	}
}
