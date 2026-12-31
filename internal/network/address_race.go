package network

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

type permanentDialError struct{ cause error }

func (e *permanentDialError) Error() string { return e.cause.Error() }
func (e *permanentDialError) Unwrap() error { return e.cause }

func nextAddress(ips []netip.Addr, ipv4 bool) (netip.Addr, []netip.Addr) {
	for i, ip := range ips {
		if ip.Unmap().Is4() == ipv4 {
			return ip, ips[i+1:]
		}
	}
	return netip.Addr{}, nil
}

func raceAddresses(ctx context.Context, ips []netip.Addr, dial func(context.Context, netip.Addr) (net.Conn, error)) (net.Conn, error) {
	if len(ips) == 1 {
		return dial(ctx, ips[0])
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		conn net.Conn
		err  error
	}
	// An unbuffered handoff leaves ownership with the dialer if the race ends.
	results := make(chan result)
	attempt := func(ip netip.Addr) {
		conn, err := dial(ctx, ip)
		select {
		case results <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}

	// Alternate two cursors over the resolver's order without copying the IPs.
	current, other := ips, ips
	ipv4 := ips[0].Unmap().Is4()
	pending, active := len(ips), 0
	var firstErr error
	for pending > 0 || active > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var fallback <-chan time.Time
		if pending > 0 {
			ip, rest := nextAddress(current, ipv4)
			current, other = other, rest
			ipv4 = !ipv4
			if !ip.IsValid() {
				continue
			}
			go attempt(ip)
			pending--
			active++
			// Only a lone attempt can start a second one without a failure.
			if active == 1 && pending > 0 {
				fallback = time.After(250 * time.Millisecond)
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-fallback:
		case r := <-results:
			active--
			if err := ctx.Err(); err != nil {
				if r.conn != nil {
					r.conn.Close()
				}
				return nil, err
			}
			if r.err == nil {
				return r.conn, nil
			}
			if _, permanent := errors.AsType[*permanentDialError](r.err); permanent {
				return nil, r.err
			}
			if firstErr == nil {
				firstErr = r.err
			}
		}
	}
	return nil, firstErr
}
