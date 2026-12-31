package app

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
)

type routeDownloads struct {
	latest  transport.Measurement
	history []transport.Measurement
}

func (n *network) transferRoute(ctx context.Context, route transport.Endpoint, kind, dst string, a candidate) error {
	addr := route.Address + a.URL
	if kind != "release" || !strings.HasPrefix(a.URL, "https://github.com/") || probeMirrorLabel(route.Name, 0) != route.Name {
		return n.transfer(ctx, addr, dst, a)
	}
	var sample transport.Measurement
	start := time.Now()
	err := n.receive(ctx, addr, dst, a, false, &sample)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return err
	}
	if err != nil {
		// Opening/writing the partial file and publishing it are local failures.
		var pathErr *os.PathError
		var linkErr *os.LinkError
		if errors.As(err, &pathErr) || errors.As(err, &linkErr) || errors.Is(err, io.ErrShortWrite) {
			return err
		}
		// Never persist a request error, URL or unverified partial byte count.
		sample = transport.Measurement{Err: "下载失败"}
	} else {
		if sample.Bytes == 0 {
			return nil
		}
		elapsed := time.Since(start)
		sample.MS = max(1, elapsed.Milliseconds())
		sample.ElapsedNS = elapsed.Nanoseconds()
	}
	n.recordDownload(route.Name, sample)
	return err
}

func (n *network) recordDownload(route string, sample transport.Measurement) {
	n.mu.Lock()
	defer n.mu.Unlock()
	sample.At = time.Now()
	if n.downloads == nil {
		n.downloads = make(map[string]*routeDownloads)
	}
	row := n.downloads[route]
	if row == nil {
		// The first append must not write into the settings snapshot's spare capacity.
		row = &routeDownloads{history: slices.Clip(n.cfg.History[route])}
		n.downloads[route] = row
	}
	if sample.Err == "" {
		row.latest = sample
	}
	row.history = append(row.history, sample)
	row.history = row.history[max(0, len(row.history)-downloadHistoryLimit):]
}

// Hand ownership of this job's results to the UI thread.
func (n *network) takeDownloads() map[string]*routeDownloads {
	n.mu.Lock()
	defer n.mu.Unlock()
	results := n.downloads
	n.downloads = nil
	return results
}

func (a *desktop) mergeDownloads(results map[string]*routeDownloads) {
	if len(results) == 0 {
		return
	}
	c := a.cfg
	now := time.Now()
	history := recentDownloadHistory(c.History, now)
	if history == nil {
		history = make(map[string][]transport.Measurement, len(results))
	}
	var latest map[string]transport.Measurement
	for route, row := range results {
		if fresh := recentAttempts(row.history, now); len(fresh) > 0 {
			history[route] = fresh
		} else {
			delete(history, route)
		}
		if row.latest.Bytes > 0 && !row.latest.At.Before(c.Downloads[route].At) {
			if latest == nil {
				latest = make(map[string]transport.Measurement, len(c.Downloads)+len(results))
				maps.Copy(latest, c.Downloads)
			}
			latest[route] = row.latest
		}
	}
	if latest != nil {
		c.Downloads = latest
	}
	c.History = history
	if a.save(c) {
		a.probeRevision.Set(a.probeRevision.Peek() + 1)
	}
}
