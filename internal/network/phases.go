package network

import "time"

// Phases contains only timings, counts and a known HTTP protocol version.
// ConnNS includes DNS, tunnels and TLS. Both RedirectNS and FirstByteNS
// start at the original request; the latter ends at the final response's
// first header byte. These intervals overlap and must not be added together.
type Phases struct {
	DNSNS         int64  `json:",omitempty"`
	ConnNS        int64  `json:",omitempty"`
	TLSNS         int64  `json:",omitempty"`
	TLSUnmeasured bool   `json:",omitempty"`
	RedirectNS    int64  `json:",omitempty"`
	FirstByteNS   int64  `json:",omitempty"`
	ReadNS        int64  `json:",omitempty"` // All body reads, including waiting for the first block.
	BodyNS        int64  `json:",omitempty"` // Rate window only, excluding the first block.
	BodyBytes     int64  `json:",omitempty"`
	Redirects     int    `json:",omitempty"`
	NewConns      int    `json:",omitempty"`
	ReusedConns   int    `json:",omitempty"`
	Protocol      string `json:",omitempty"`
}

// BodyWindow measures the bytes received after the first nonempty read.
// The first block may have arrived before Read was called.
type BodyWindow struct {
	started bool
	first   time.Time
	elapsed time.Duration
	bytes   int64
}

func (w *BodyWindow) Add(count int, at time.Time) {
	if count <= 0 {
		return
	}
	if !w.started {
		w.started = true
		w.first = at
		return
	}
	w.elapsed = at.Sub(w.first)
	w.bytes += int64(count)
}

func (w *BodyWindow) Apply(p *Phases) {
	p.BodyNS = w.elapsed.Nanoseconds()
	p.BodyBytes = w.bytes
}
