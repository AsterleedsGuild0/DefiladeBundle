package app

import (
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"testing"
	"testing/synctest"
	"time"

	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
)

type phasedAsset struct{ delayedAsset }

func (s phasedAsset) RoundTrip(req *http.Request) (*http.Response, error) {
	trace := httptrace.ContextClientTrace(req.Context())
	trace.GetConn(req.URL.Host)
	redirect := req.URL.Host == "github.com"
	if redirect {
		trace.DNSStart(httptrace.DNSStartInfo{})
		time.Sleep(5 * time.Millisecond)
		trace.DNSDone(httptrace.DNSDoneInfo{})
		time.Sleep(7 * time.Millisecond)
		trace.TLSHandshakeStart()
		time.Sleep(13 * time.Millisecond)
		trace.TLSHandshakeDone(tls.ConnectionState{}, nil)
	} else {
		time.Sleep(2 * time.Millisecond)
	}
	trace.GotConn(httptrace.GotConnInfo{Reused: !redirect})
	time.Sleep(19 * time.Millisecond)
	trace.GotFirstResponseByte()
	resp, err := s.delayedAsset.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Proto = "HTTP/2.0"
	if redirect {
		resp.Proto = "HTTP/1.1"
	}
	return resp, nil
}

func TestProbePhasesRedirectAndBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, err := connect(transport.Settings{Mode: transport.Direct}, nil)
		must(t, err)
		n.client.Transport = phasedAsset{"progress"}
		a := candidate{URL: "https://github.com/example/release", Size: 3, Hash: storage.Digest([]byte("abc"))}
		got := n.probe(t.Context(), transport.Endpoint{}, a, "release")
		// delayedAsset adds 700 ms per hop and three reads spaced 600 ms apart.
		const ms = int64(time.Millisecond)
		want := transport.Phases{
			DNSNS: 5 * ms, ConnNS: 27 * ms, TLSNS: 13 * ms,
			NewConns: 1, ReusedConns: 1, Protocol: "HTTP/2.0",
			Redirects: 1, RedirectNS: 744 * ms, FirstByteNS: 765 * ms,
			ReadNS: 1800 * ms, BodyNS: 1200 * ms, BodyBytes: 2,
		}
		if got.Phases != want || got.Bytes != 3 || got.ElapsedNS != 3265*ms || got.MS != 3265 || got.Err != "" {
			t.Fatalf("unexpected measurement: %+v, want phases %+v", got, want)
		}
	})
}

func TestProbePhasesSingleReadRaw(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, err := connect(transport.Settings{Mode: transport.Direct}, nil)
		must(t, err)
		n.client.Transport = fakeServer(func(req *http.Request) (int, http.Header, string) {
			time.Sleep(3 * time.Millisecond)
			httptrace.ContextClientTrace(req.Context()).GotFirstResponseByte()
			return 200, nil, "abc"
		})
		a := candidate{URL: "https://example.invalid/raw", Hash: storage.Digest([]byte("abc"))}
		got := n.probe(t.Context(), transport.Endpoint{}, a, "raw")
		want := transport.Phases{FirstByteNS: int64(3 * time.Millisecond)}
		if got.Phases != want || got.MS != 3 || got.Bytes != 0 || got.ElapsedNS != 0 || got.Err != "" {
			t.Fatalf("unexpected single-read raw sample: %+v", got)
		}
	})
}

func TestProbePhasesDiscardedOnHashMismatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, err := connect(transport.Settings{Mode: transport.Direct}, nil)
		must(t, err)
		n.client.Transport = phasedAsset{"progress"}
		a := candidate{URL: "https://github.com/example/release", Size: 3, Hash: storage.Digest([]byte("xyz"))}
		got := n.probe(t.Context(), transport.Endpoint{}, a, "release")
		if got != (transport.Measurement{Err: badHash.Error()}) {
			t.Fatalf("unverified measurement retained: %+v", got)
		}
	})
}
