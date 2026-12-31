package network

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestRaceAddressesImmediateFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v6a, v6b := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
		v4a, v4b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
		first := errors.New("first IPv6 handshake failed")
		start := time.Now()
		var tried []netip.Addr
		_, err := raceAddresses(t.Context(), []netip.Addr{v6a, v6b, v4a, v4b}, func(_ context.Context, ip netip.Addr) (net.Conn, error) {
			tried = append(tried, ip)
			if ip == v6a {
				return nil, first
			}
			return nil, io.EOF
		})
		if !errors.Is(err, first) {
			t.Fatalf("all attempts failed: got %v, want %v", err, first)
		}
		if want := []netip.Addr{v6a, v4a, v6b, v4b}; !slices.Equal(tried, want) {
			t.Fatalf("attempts = %v, want %v", tried, want)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("fallback after failure waited %v", elapsed)
		}
	})
}

func TestRaceAddressesStalledDial(t *testing.T) {
	v6a, v6b := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
	v4 := netip.MustParseAddr("192.0.2.1")
	for _, tc := range []struct {
		name   string
		ips    []netip.Addr
		second netip.Addr
		cancel bool
	}{
		{"dual stack", []netip.Addr{v6a, v6b, v4}, v4, false},
		{"same family", []netip.Addr{v6a, v6b}, v6b, false},
		{"canceled during success", []netip.Addr{v6a, v6b, v4}, v4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				late, latePeer := net.Pipe()
				defer latePeer.Close()
				second, secondPeer := net.Pipe()
				defer secondPeer.Close()
				defer second.Close()
				start := time.Now()
				conn, err := raceAddresses(ctx, tc.ips, func(ctx context.Context, ip netip.Addr) (net.Conn, error) {
					switch ip {
					case v6a:
						<-ctx.Done()
						return late, nil // A successful handshake racing cancellation.
					case tc.second:
						if delay := time.Since(start); delay <= 0 || delay > 250*time.Millisecond {
							t.Errorf("fallback delay = %v", delay)
						}
						time.Sleep(300 * time.Millisecond) // Keep both slots occupied past another stagger.
						if tc.cancel {
							cancel()
						}
						return second, nil
					default:
						t.Errorf("unexpected third attempt: %v", ip)
						return nil, io.EOF
					}
				})
				synctest.Wait()
				if tc.cancel {
					if conn != nil || !errors.Is(err, context.Canceled) {
						t.Fatalf("canceled race returned %v, %v", conn, err)
					}
					checkRacePeerClosed(t, secondPeer)
				} else if err != nil || conn != second || conn.SetDeadline(time.Time{}) != nil {
					t.Fatalf("expected open fallback connection, got %v, %v", conn, err)
				}
				checkRacePeerClosed(t, latePeer)
			})
		})
	}
}

func checkRacePeerClosed(t *testing.T, peer net.Conn) {
	t.Helper()
	peer.SetReadDeadline(time.Now().Add(time.Millisecond))
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("losing connection: read = %v, want EOF", err)
	}
}

func TestRaceAddressesPermanentFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ips := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.3")}
		certErr := &tls.CertificateVerificationError{Err: errors.New("untrusted certificate")}
		_, err := raceAddresses(t.Context(), ips, func(_ context.Context, ip netip.Addr) (net.Conn, error) {
			switch ip {
			case ips[0]:
				return nil, io.EOF
			case ips[1]:
				return nil, fmt.Errorf("TLS: %w", &permanentDialError{certErr})
			default:
				t.Errorf("retried after certificate failure: %v", ip)
				return nil, io.EOF
			}
		})
		if !errors.Is(err, certErr) {
			t.Fatalf("certificate failure lost: %v", err)
		}
	})
}
