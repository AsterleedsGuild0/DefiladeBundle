package network

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"
)

// DialTLSContext failures happen before net/http emits its TLS trace events.
var ErrSOCKSHandshakeEOF = errors.New("TLS handshake closed early over SOCKS5")

var ErrSOCKSAuth = errors.New("SOCKS5 代理认证失败，请检查代理认证方式、用户名和密码")

func socksDialError(err error) error {
	// x/net/internal/socks exposes no typed auth errors. Match only its
	// local cause, never the formatted proxy address or target hostname.
	op, ok := err.(*net.OpError)
	if !ok {
		return err
	}
	reason := op.Err.Error()
	switch reason {
	case "no acceptable authentication methods", "username/password authentication failed",
		"invalid username/password", "invalid username/password version":
		return &permanentDialError{ErrSOCKSAuth}
	}
	if strings.HasPrefix(reason, "unsupported authentication method ") {
		return &permanentDialError{ErrSOCKSAuth}
	}
	return err
}

type localSOCKS struct {
	dial    func(context.Context, string, string) (net.Conn, error)
	lookup  lookupIP
	timeout time.Duration
}

func (s localSOCKS) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return s.connect(ctx, network, address, nil)
}

func (s localSOCKS) connect(ctx context.Context, network, address string, config *tls.Config) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	// Transport can detach a dial from its original request. Give all candidates
	// one budget, including the DNS lookup, proxy negotiation and TLS handshake.
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	ips, err := s.lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, &net.DNSError{Err: "DNS 未返回地址", Name: host, IsNotFound: true}
	}
	if config != nil && config.ServerName == "" {
		config.ServerName = host
	}
	return raceAddresses(ctx, ips, func(ctx context.Context, ip netip.Addr) (net.Conn, error) {
		conn, err := s.dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err != nil || config == nil {
			return conn, err
		}
		// A SOCKS CONNECT success only confirms the tunnel. Do not send an HTTP
		// request (or its credentials) until a verified TLS connection wins.
		secure := tls.Client(conn, config)
		if err := secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, ErrSOCKSHandshakeEOF
			}
			if _, ok := err.(*net.OpError); ok {
				return nil, err
			}
			// Certificate and protocol failures must not trigger address fallback.
			return nil, &permanentDialError{err}
		}
		return secure, nil
	})
}
