package main

import (
	"context"
	"errors"
	"golang.org/x/net/proxy"
	"net"
	"net/http"
	"net/url"
	"time"
)

const system = "系统代理"
const direct = "直连"
const custom = "自定义"

func httpClient(c settings) (*http.Client, error) {
	dial := &net.Dialer{Timeout: c.timeout(), KeepAlive: 30 * time.Second}
	tr := &http.Transport{DialContext: dial.DialContext, ResponseHeaderTimeout: c.timeout(), TLSHandshakeTimeout: c.timeout(), IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 3, ForceAttemptHTTP2: true}
	switch c.Mode {
	case system:
		tr.Proxy = systemProxy
	case direct:
	case custom:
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
			tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if u.Scheme == "socks5" {
					host, port, e := net.SplitHostPort(address)
					if e != nil {
						return nil, e
					}
					ips, e := net.DefaultResolver.LookupHost(ctx, host)
					if e != nil {
						return nil, e
					}
					if len(ips) == 0 {
						return nil, errors.New("DNS 未返回地址")
					}
					address = net.JoinHostPort(ips[0], port)
				}
				return s.(proxy.ContextDialer).DialContext(ctx, network, address)
			}
		default:
			return nil, errors.New("代理仅支持 HTTP、HTTPS、SOCKS5、SOCKS5H")
		}
	default:
		return nil, errors.New("代理模式无效")
	}
	return &http.Client{Transport: tr, Timeout: c.timeout(), CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 8 || !secureURL(r.URL.String()) {
			return errors.New("不安全的重定向")
		}
		return nil
	}}, nil
}
