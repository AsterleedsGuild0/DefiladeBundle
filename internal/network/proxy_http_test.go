package network

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPClientHTTPProxy(t *testing.T) {
	const user, password = "proxy-user", "p@ss:/%?#"
	const authorization = "Bearer test-origin-token"
	proxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	for _, tc := range []struct {
		name, scheme      string
		reject, untrusted bool
	}{
		{"HTTP", "http", false, false},
		{"HTTPS", "https", false, false},
		{"HTTP 407", "http", true, false},
		{"HTTPS 407", "https", true, false},
		{"HTTPS untrusted", "https", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var connects, requests atomic.Int32
			target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.TLS == nil || r.Method != http.MethodGet {
					t.Error("expected a GET over TLS in the tunnel")
				}
				if !slices.Equal(r.Header.Values("Authorization"), []string{authorization}) || r.Header.Values("Proxy-Authorization") != nil {
					t.Error("target must receive only the origin credentials")
				}
				w.Header().Set("Connection", "close")
				w.WriteHeader(http.StatusNoContent)
			}))
			defer target.Close()
			addr := target.Listener.Addr().String()
			proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connects.Add(1)
				if r.Method != http.MethodConnect || r.RequestURI != addr || (r.TLS != nil) != (tc.scheme == "https") {
					t.Error("unexpected proxy request or transport")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if !slices.Equal(r.Header.Values("Proxy-Authorization"), []string{proxyAuth}) || r.Header.Values("Authorization") != nil {
					t.Error("CONNECT must carry only the proxy credentials")
				}
				if tc.reject {
					w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
					w.WriteHeader(http.StatusProxyAuthRequired)
					return
				}
				serveHTTPTestTunnel(t, w, addr)
			}))
			roots := x509.NewCertPool()
			if tc.scheme == "https" {
				proxy.StartTLS()
				if !tc.untrusted {
					roots.AddCert(proxy.Certificate())
				}
			} else {
				proxy.Start()
			}
			defer proxy.Close()
			// httptest uses the same certificate for both loopback servers.
			if !tc.untrusted {
				roots.AddCert(target.Certificate())
			}
			client, err := HTTPClient(Settings{Mode: Custom, Proxy: proxy.URL, User: user, Password: password})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseIdleConnections()
			tr := client.Transport.(*http.Transport)
			if tr.TLSClientConfig == nil {
				tr.TLSClientConfig = &tls.Config{}
			}
			tr.TLSClientConfig.RootCAs = roots
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", authorization)
			resp, err := client.Do(req)
			if resp != nil {
				defer resp.Body.Close()
			}
			switch {
			case tc.untrusted:
				var unknown x509.UnknownAuthorityError
				if !errors.As(err, &unknown) || connects.Load() != 0 || requests.Load() != 0 {
					t.Fatalf("expected certificate rejection before CONNECT; err = %v, proxy = %d, target = %d", err, connects.Load(), requests.Load())
				}
			case tc.reject:
				if !errors.Is(err, ErrHTTPProxyAuth) || connects.Load() != 1 || requests.Load() != 0 {
					t.Fatalf("expected one rejected CONNECT; err = %v, proxy = %d, target = %d", err, connects.Load(), requests.Load())
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != http.StatusNoContent || connects.Load() != 1 || requests.Load() != 1 {
					t.Fatalf("status = %d, proxy = %d, target = %d", resp.StatusCode, connects.Load(), requests.Load())
				}
			}
		})
	}
}

func serveHTTPTestTunnel(t *testing.T, w http.ResponseWriter, addr string) {
	t.Helper()
	upstream, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Error(err)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	client, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		t.Error(err)
		return
	}
	go func() {
		io.Copy(upstream, rw.Reader)
		upstream.Close()
	}()
	io.Copy(client, upstream)
}
