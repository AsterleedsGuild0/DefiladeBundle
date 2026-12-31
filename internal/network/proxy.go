package network

import (
	"context"
	"crypto/tls"
	"errors"
	"golang.org/x/net/proxy"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

const System = "系统代理"
const Direct = "直连"
const Custom = "自定义"

var ErrHTTPProxyAuth = errors.New("HTTP 407：代理认证失败，请检查代理用户名和密码")

func HTTPClient(c Settings) (*http.Client, error) {
	return httpClient(c, net.DefaultResolver.LookupNetIP)
}

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)

func httpClient(c Settings, lookup lookupIP) (*http.Client, error) {
	dial := &net.Dialer{Timeout: c.Timeout(), KeepAlive: 30 * time.Second}
	tr := &http.Transport{DialContext: dial.DialContext, ResponseHeaderTimeout: c.Timeout(), TLSHandshakeTimeout: c.Timeout(), IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 3, ForceAttemptHTTP2: true}
	// net/http otherwise discards the CONNECT status and returns the proxy's reason phrase.
	tr.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		if resp.StatusCode == http.StatusProxyAuthRequired {
			return ErrHTTPProxyAuth
		}
		return nil
	}
	switch c.Mode {
	case System:
		tr.Proxy = systemProxy
	case Direct:
	case Custom:
		u, e := url.Parse(c.Proxy)
		if e != nil || u.Hostname() == "" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("代理格式示例：http://127.0.0.1:7890")
		}
		var auth *proxy.Auth
		if c.User != "" {
			u.User = url.UserPassword(c.User, c.Password)
			auth = &proxy.Auth{User: c.User, Password: c.Password}
		}
		switch u.Scheme {
		case "http", "https":
			tr.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			s, e := proxy.SOCKS5("tcp", u.Host, auth, dial)
			if e != nil {
				return nil, e
			}
			socks := s.(proxy.ContextDialer)
			tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, err := socks.DialContext(ctx, network, address)
				return conn, socksDialError(err)
			}
			if u.Scheme == "socks5" {
				local := localSOCKS{dial: tr.DialContext, lookup: lookup, timeout: c.Timeout()}
				tr.DialContext = local.dialContext
				// Transport sets up ALPN before dialing. Clone its config per destination.
				tr.TLSClientConfig = &tls.Config{}
				tr.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					return local.connect(ctx, network, address, tr.TLSClientConfig.Clone())
				}
			}
		default:
			return nil, errors.New("代理仅支持 HTTP、HTTPS、SOCKS5、SOCKS5H")
		}
	default:
		return nil, errors.New("代理模式无效")
	}
	return &http.Client{Transport: tr, Timeout: c.Timeout(), CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 8 || !SecureURL(r.URL.String()) {
			return errors.New("不安全的重定向")
		}
		return nil
	}}, nil
}
