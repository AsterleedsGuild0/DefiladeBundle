package app

import (
	"crypto/tls"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"net/http"
	"net/http/httptrace"
	"sync"
	"time"
)

// Probe only the transport already selected for this client. Each RoundTrip
// gets its own trace: a detached dial can finish after the next redirect.
type probeTransport struct {
	http.RoundTripper
	start  time.Time
	phases transport.Phases
}

// A local SOCKS race can resolve the proxy concurrently on multiple dials.
// Count the union of overlapping intervals, not their sum.
type phaseClock struct {
	active int
	start  time.Time
	ns     int64
}

func (c *phaseClock) begin() {
	if c.active == 0 {
		c.start = time.Now()
	}
	c.active++
}

func (c *phaseClock) end() {
	if c.active == 0 {
		return
	}
	c.active--
	if c.active == 0 {
		c.ns += time.Since(c.start).Nanoseconds()
	}
}

func (p *probeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response != nil {
		p.phases.Redirects++
		p.phases.RedirectNS = time.Since(p.start).Nanoseconds()
	}
	var mu sync.Mutex
	var hop transport.Phases
	var conn time.Time
	var dns, handshake phaseClock
	// localSOCKS authenticates TLS before DialTLSContext returns. The
	// subsequent net/http handshake callback only sees an already-secure conn.
	tr, ok := p.RoundTripper.(*http.Transport)
	customTLS := ok && tr.DialTLSContext != nil
	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			mu.Lock()
			conn = time.Now()
			dns, handshake = phaseClock{}, phaseClock{}
			mu.Unlock()
		},
		DNSStart: func(httptrace.DNSStartInfo) {
			mu.Lock()
			dns.begin()
			mu.Unlock()
		},
		DNSDone: func(httptrace.DNSDoneInfo) {
			mu.Lock()
			dns.end()
			mu.Unlock()
		},
		TLSHandshakeStart: func() {
			mu.Lock()
			handshake.begin()
			mu.Unlock()
		},
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			mu.Lock()
			handshake.end()
			mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			mu.Lock()
			if !conn.IsZero() {
				hop.ConnNS += time.Since(conn).Nanoseconds()
				conn = time.Time{}
			}
			if info.Reused {
				hop.ReusedConns++
			} else {
				hop.NewConns++
				hop.DNSNS += dns.ns
				if customTLS {
					hop.TLSUnmeasured = true
				} else {
					hop.TLSNS += handshake.ns
				}
			}
			mu.Unlock()
		},
		GotFirstResponseByte: func() {
			mu.Lock()
			hop.FirstByteNS = time.Since(p.start).Nanoseconds()
			mu.Unlock()
		},
	}
	ctx := httptrace.WithClientTrace(req.Context(), trace)
	resp, err := p.RoundTripper.RoundTrip(req.WithContext(ctx))
	if err != nil {
		return resp, err
	}
	mu.Lock()
	p.phases.DNSNS += hop.DNSNS
	p.phases.ConnNS += hop.ConnNS
	p.phases.TLSNS += hop.TLSNS
	p.phases.TLSUnmeasured = p.phases.TLSUnmeasured || hop.TLSUnmeasured
	p.phases.NewConns += hop.NewConns
	p.phases.ReusedConns += hop.ReusedConns
	p.phases.FirstByteNS = hop.FirstByteNS
	mu.Unlock()
	return resp, nil
}
