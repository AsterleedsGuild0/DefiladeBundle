package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
)

func TestHTTPClientSOCKS(t *testing.T) {
	const v6, v4 = "2001:db8::1", "192.0.2.1"
	for _, tc := range []struct {
		name, scheme, host string
		status             int
		eofOnV6            bool
		wantTargets        []string
	}{
		{"TLS EOF", "socks5", "example.com", 200, true, []string{v6, v4}},
		{"all TLS EOF", "socks5", "example.com", 0, true, []string{v6, v4}},
		{"bad certificate", "socks5", "wrong.invalid", 0, false, []string{v6}},
		{"unauthorized", "socks5", "example.com", 401, false, []string{v6}},
		{"forbidden", "socks5", "example.com", 403, false, []string{v6}},
		{"remote DNS", "socks5h", "example.com", 200, false, []string{"example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Host != tc.host {
					t.Errorf("Host = %q, want %q", r.Host, tc.host)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				io.WriteString(w, "through SOCKS")
			}))
			server.EnableHTTP2 = true
			proxy := &socksTestListener{Listener: server.Listener}
			server.Listener = proxy
			server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				if hello.ServerName != tc.host {
					t.Errorf("SNI = %q, want %q", hello.ServerName, tc.host)
				}
				if tc.eofOnV6 && (tc.status == 0 || hello.Conn.(*socksTestConn).target == v6) {
					// Close after reading ClientHello, before TLS can send an alert.
					hello.Conn.Close()
					return nil, io.EOF
				}
				return nil, nil
			}}
			server.StartTLS()
			defer func() {
				server.Close()
				if !slices.Equal(proxy.targets, tc.wantTargets) {
					t.Errorf("SOCKS targets = %v, want %v", proxy.targets, tc.wantTargets)
				}
				want := int32(1)
				if tc.status == 0 {
					want = 0
				}
				if got := requests.Load(); got != want {
					t.Errorf("HTTP requests = %d, want %d", got, want)
				}
			}()

			settings := Settings{Mode: Custom, Proxy: tc.scheme + "://" + proxy.Addr().String()}
			client, err := httpClient(settings, func(_ context.Context, _, host string) ([]netip.Addr, error) {
				if tc.scheme == "socks5h" || host != tc.host {
					t.Errorf("unexpected local DNS lookup for %q", host)
				}
				return []netip.Addr{netip.MustParseAddr(v6), netip.MustParseAddr(v4)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseIdleConnections()
			tr := client.Transport.(*http.Transport)
			if tr.TLSClientConfig == nil {
				tr.TLSClientConfig = &tls.Config{}
			}
			tr.TLSClientConfig.RootCAs = x509.NewCertPool()
			tr.TLSClientConfig.RootCAs.AddCert(server.Certificate())
			resp, err := client.Get("https://" + tc.host + "/")
			if err != nil {
				if tc.eofOnV6 && tc.status == 0 {
					if !errors.Is(err, ErrSOCKSHandshakeEOF) {
						t.Fatalf("lost TLS failure after exhausting addresses: %v", err)
					}
					return
				}
				var mismatch x509.HostnameError
				if tc.status != 0 || !errors.As(err, &mismatch) {
					t.Fatal(err)
				}
				return
			}
			defer resp.Body.Close()
			if resp.ProtoMajor != 2 {
				t.Fatalf("lost HTTP/2 negotiation: %s", resp.Proto)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != tc.status || string(body) != "through SOCKS" {
				t.Fatalf("response = %d %q, %v; want %d through SOCKS", resp.StatusCode, body, err, tc.status)
			}
		})
	}
}

// Handle SOCKS CONNECT on the loopback socket before httptest takes over TLS.
type socksTestListener struct {
	net.Listener
	targets []string
}

type socksTestConn struct {
	net.Conn
	target string
}

func (l *socksTestListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	host, err := acceptSOCKSConnect(c)
	if err != nil {
		c.Close()
		return nil, err
	}
	l.targets = append(l.targets, host)
	return &socksTestConn{Conn: c, target: host}, nil
}

func acceptSOCKSConnect(c net.Conn) (string, error) {
	var buf [257]byte
	read := func(n int) error {
		_, err := io.ReadFull(c, buf[:n])
		return err
	}
	if err := read(3); err != nil || string(buf[:3]) != "\x05\x01\x00" {
		return "", fmt.Errorf("SOCKS greeting %x: %v", buf[:3], err)
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	if err := read(4); err != nil || string(buf[:3]) != "\x05\x01\x00" {
		return "", fmt.Errorf("SOCKS CONNECT %x: %v", buf[:4], err)
	}
	kind := buf[3]
	var n int
	switch kind {
	case 1:
		n = net.IPv4len
	case 4:
		n = net.IPv6len
	case 3:
		if err := read(1); err != nil {
			return "", err
		}
		n = int(buf[0])
	default:
		return "", fmt.Errorf("SOCKS address type %d", kind)
	}
	if err := read(n + 2); err != nil {
		return "", err
	}
	if port := binary.BigEndian.Uint16(buf[n:]); port != 443 {
		return "", fmt.Errorf("SOCKS port %d, want 443", port)
	}
	var host string
	if kind == 3 {
		host = string(buf[:n])
		if net.ParseIP(host) != nil {
			return "", fmt.Errorf("SOCKS IP %q sent as domain", host)
		}
	} else {
		host = net.IP(buf[:n]).String()
	}
	_, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	return host, err
}
