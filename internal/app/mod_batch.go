package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
)

// Only repositories used by multiple MODs need a batch-local cache. Share
// immutable responses, not candidates: archive names and prerelease rules vary.
type sharedRepoKey struct{}
type sharedRepo struct {
	name     string
	mu       sync.Mutex
	requests map[string]func() ([]byte, error)
}

func (s *sharedRepo) metadata(ctx context.Context, n *network, addr string) ([]byte, error) {
	s.mu.Lock()
	fetch := s.requests[addr]
	if fetch == nil {
		fetch = sync.OnceValues(func() ([]byte, error) { return n.fetchMetadata(ctx, addr) })
		s.requests[addr] = fetch
	}
	s.mu.Unlock()
	return fetch()
}

func (n *network) checkMods(ctx context.Context, rows map[string]item, installed func(string) bool) ([]string, error) {
	var ids, others []string
	for id, it := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if it.Err != "" || it.Registry != nil || it.Mod.Provider == "manual" {
			continue
		}
		if installed != nil && installed(id) {
			ids = append(ids, id)
		} else {
			others = append(others, id)
		}
	}
	slices.Sort(ids)
	slices.Sort(others)
	ids = append(ids, others...)

	results := make([]struct {
		shared *sharedRepo
		latest candidate
		err    error
	}, len(ids))
	first := make(map[string]int)
	for i, id := range ids {
		m := rows[id].Mod
		if m.Provider == "https" {
			continue
		}
		key := strings.ToLower(m.Repo)
		if j, ok := first[key]; ok {
			if results[j].shared == nil {
				results[j].shared = &sharedRepo{name: rows[ids[j]].Mod.Repo, requests: make(map[string]func() ([]byte, error))}
			}
			results[i].shared = results[j].shared
		} else {
			first[key] = i
		}
	}

	// The dispatcher alone reports progress. Workers own distinct result slots;
	// rows is read-only until they all exit, including on cancellation.
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(3, len(ids)) {
		wg.Go(func() {
			for i := range work {
				if ctx.Err() != nil {
					return
				}
				m := rows[ids[i]].Mod
				r := &results[i]
				checkCtx := ctx
				if r.shared != nil {
					m.Repo = r.shared.name
					checkCtx = context.WithValue(ctx, sharedRepoKey{}, r.shared)
					r.shared = nil
				}
				r.latest, r.err = n.latest(checkCtx, m)
			}
		})
	}
dispatch:
	for i, id := range ids {
		select {
		case <-ctx.Done():
			break dispatch
		case work <- i:
			if n.progress != nil && ctx.Err() == nil {
				n.progress("检查 "+rows[id].Mod.Name, -1)
			}
		}
	}
	close(work)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var issues []string
	for i, id := range ids {
		it := rows[id]
		it.Latest = results[i].latest
		if err := results[i].err; err != nil {
			it.Err = err.Error()
			var quota *quotaError
			if !errors.As(err, &quota) {
				issues = append(issues, it.Mod.Name+"："+it.Err)
			}
		}
		rows[id] = it
	}
	return issues, nil
}
