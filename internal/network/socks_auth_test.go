package network

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestHTTPClientSOCKSAuth(t *testing.T) {
	for _, tc := range []struct {
		name, scheme   string
		method, status byte
		wantAttempts   int
	}{
		{"password rejected", "socks5", 2, 1, 1},
		{"no acceptable method", "socks5", 0xff, 0, 1},
		{"remote DNS password rejected", "socks5h", 2, 1, 1},
		{"remote DNS no acceptable method", "socks5h", 0xff, 0, 1},
		{"host unreachable after authentication", "socks5", 2, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			proxy := &socksAuthListener{Listener: server.Listener, t: t, method: tc.method, status: tc.status}
			server.Listener = proxy
			server.Start()
			defer func() {
				server.Close()
				if proxy.attempts != tc.wantAttempts {
					t.Errorf("SOCKS connections = %d, want %d", proxy.attempts, tc.wantAttempts)
				}
			}()

			settings := Settings{Mode: Custom, Proxy: tc.scheme + "://" + proxy.Addr().String(), User: "user", Password: "pass"}
			client, err := httpClient(settings, func(_ context.Context, _, host string) ([]netip.Addr, error) {
				if tc.scheme == "socks5h" || host != "target.invalid" {
					t.Errorf("unexpected local DNS lookup for %q", host)
				}
				return []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.3")}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseIdleConnections()
			resp, err := client.Get("http://target.invalid/")
			if err == nil {
				resp.Body.Close()
			}
			if tc.method == 0xff || tc.status != 0 {
				if !errors.Is(err, ErrSOCKSAuth) {
					t.Fatalf("GET error = %v, want ErrSOCKSAuth", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("GET status = %d, want 204", resp.StatusCode)
			}
		})
	}
}

type socksAuthListener struct {
	net.Listener
	t              *testing.T
	method, status byte
	attempts       int
}

func (l *socksAuthListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		l.attempts++
		c.SetDeadline(time.Now().Add(5 * time.Second))
		exchange := func(want string, reply ...byte) bool {
			var buf [16]byte
			if _, err := io.ReadFull(c, buf[:len(want)]); err != nil || string(buf[:len(want)]) != want {
				l.t.Errorf("unexpected SOCKS frame on attempt %d: %v", l.attempts, err)
				return false
			}
			if _, err := c.Write(reply); err != nil {
				l.t.Error(err)
				return false
			}
			return true
		}
		if !exchange("\x05\x02\x00\x02", 5, l.method) || l.method == 0xff ||
			!exchange("\x01\x04user\x04pass", 1, l.status) || l.status != 0 {
			c.Close()
			continue
		}
		// Only 192.0.2.2:80 is reachable; the second CONNECT must change IP.
		if l.attempts == 1 {
			exchange("\x05\x01\x00\x01\xc0\x00\x02\x01\x00\x50", 5, 4, 0, 1, 0, 0, 0, 0, 0, 0)
		} else if exchange("\x05\x01\x00\x01\xc0\x00\x02\x02\x00\x50", 5, 0, 0, 1, 127, 0, 0, 1, 0, 0) {
			return c, nil
		}
		c.Close()
	}
}
