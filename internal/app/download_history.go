package app

import (
	"cmp"
	"slices"
	"time"

	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
)

const (
	downloadHistoryLimit = 12
	downloadHistoryTTL   = 24 * time.Hour
)

// Attempts are appended oldest first. Never modify a slice shared with a job.
func recentAttempts(history []transport.Measurement, now time.Time) []transport.Measurement {
	history = history[max(0, len(history)-downloadHistoryLimit):]
	stale := func(m transport.Measurement) bool {
		age := now.Sub(m.At)
		return age < 0 || age >= downloadHistoryTTL
	}
	for len(history) > 0 && stale(history[0]) {
		history = history[1:]
	}
	// A clock adjustment can leave future timestamps among recent attempts.
	if slices.ContainsFunc(history, stale) {
		return slices.DeleteFunc(slices.Clone(history), stale)
	}
	return history
}

func recentDownloadHistory(history map[string][]transport.Measurement, now time.Time) map[string][]transport.Measurement {
	var recent map[string][]transport.Measurement
	for route, samples := range history {
		if fresh := recentAttempts(samples, now); len(fresh) > 0 {
			if recent == nil {
				recent = make(map[string][]transport.Measurement, len(history))
			}
			recent[route] = fresh
		}
	}
	return recent
}

type downloadSummary struct {
	successes, attempts int
	bytes, elapsedNS    float64
	lastSuccess         time.Time
}

func summarizeDownloads(history []transport.Measurement, now time.Time) downloadSummary {
	var s downloadSummary
	for _, m := range recentAttempts(history, now) {
		if m.Err != "" {
			s.attempts++
			continue
		}
		ns := float64(m.ElapsedNS)
		if ns <= 0 {
			ns = float64(m.MS) * float64(time.Millisecond)
		}
		if m.Bytes <= 0 || ns <= 0 {
			continue
		}
		s.attempts++
		s.successes++
		s.bytes += float64(m.Bytes)
		s.elapsedNS += ns
		if m.At.After(s.lastSuccess) {
			s.lastSuccess = m.At
		}
	}
	return s
}

// Pool network bytes and elapsed time, not per-file rates: a tiny resumed tail
// should not have as much influence as a complete archive.
func (s downloadSummary) rate() float64 {
	if s.successes == 0 {
		return 0
	}
	return s.bytes * float64(time.Second) / s.elapsedNS
}

func downloadStats(c transport.Settings, route string, now time.Time) (successes, attempts int, bytesPerSecond int64) {
	s := summarizeDownloads(c.History[route], now)
	return s.successes, s.attempts, int64(s.rate())
}

func (s downloadSummary) score(now time.Time) float64 {
	// Don't demote a route for one failure, or promote it on tiny transfers.
	if s.attempts >= 2 && 2*s.successes < s.attempts {
		return -1
	}
	if s.bytes < 64<<10 || s.elapsedNS < float64(10*time.Millisecond) {
		return 0
	}
	freshness := 1 - float64(now.Sub(s.lastSuccess))/float64(2*downloadHistoryTTL)
	return s.rate() * float64(s.successes) / float64(s.attempts) * freshness
}

// Called under n.mu so later downloads in a batch can use completed attempts.
func (n *network) rankRoutes(list []transport.Endpoint, kind string) {
	var scores map[string]float64
	if kind == "release" && (len(n.cfg.History) != 0 || len(n.downloads) != 0) {
		now := time.Now()
		scores = make(map[string]float64, len(list))
		for _, route := range list {
			history := n.cfg.History[route.Name]
			if row := n.downloads[route.Name]; row != nil {
				history = row.history
			}
			scores[route.Name] = summarizeDownloads(history, now).score(now)
		}
	}
	quick := func(m transport.Endpoint) int64 {
		ms := n.cfg.Timings[m.Name+"/"+kind].MS
		if ms <= 0 {
			return 1 << 50
		}
		return ms
	}
	slices.SortStableFunc(list, func(a, b transport.Endpoint) int {
		if order := cmp.Compare(scores[b.Name], scores[a.Name]); order != 0 {
			return order
		}
		return cmp.Compare(quick(a), quick(b))
	})
}
