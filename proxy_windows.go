package main

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/net/proxy"
	"golang.org/x/sys/windows"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unsafe"
)

const system = "系统代理"
const direct = "直连"
const custom = "自定义"

var winhttp = windows.NewLazySystemDLL("winhttp.dll")
var globalFree = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")

func freeString(p *uint16) {
	if p != nil {
		globalFree.Call(uintptr(unsafe.Pointer(p)))
	}
}
func proxyRule(target *url.URL, rules, bypass string) (*url.URL, error) {
	host := strings.ToLower(target.Hostname())
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(c rune) bool { return c == ';' || c == ' ' })
	}
	for _, pattern := range split(strings.ToLower(bypass)) {
		ok, _ := path.Match(pattern, host)
		if ok || pattern == "<local>" && !strings.Contains(host, ".") {
			return nil, nil
		}
	}
	for _, rule := range split(rules) {
		scheme, addr, has := strings.Cut(rule, "=")
		if !has {
			addr = rule
		} else if scheme != target.Scheme {
			continue
		}
		if !strings.Contains(addr, "://") {
			addr = "http://" + addr
		}
		return url.Parse(addr)
	}
	return nil, nil
}
func systemProxy(r *http.Request) (*url.URL, error) {
	var cfg struct {
		Detect             uint32
		PAC, Proxy, Bypass *uint16
	}
	ok, _, err := winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser").Call(uintptr(unsafe.Pointer(&cfg)))
	if ok == 0 {
		if err == windows.ERROR_FILE_NOT_FOUND {
			return nil, nil
		}
		return nil, err
	}
	defer freeString(cfg.PAC)
	defer freeString(cfg.Proxy)
	defer freeString(cfg.Bypass)
	if cfg.PAC != nil || cfg.Detect != 0 {
		var opt struct {
			Flags, Detect uint32
			URL           *uint16
			Reserved      uintptr
			Flags2, Logon uint32
		}
		if cfg.PAC != nil {
			opt.Flags = 2
			opt.URL = cfg.PAC
		} else {
			opt.Flags = 1
			opt.Detect = 3
		}
		var info struct {
			Access        uint32
			Proxy, Bypass *uint16
		}
		session, _, e := winhttp.NewProc("WinHttpOpen").Call(0, 1, 0, 0, 0)
		if session == 0 {
			return nil, e
		}
		defer winhttp.NewProc("WinHttpCloseHandle").Call(session)
		raw, _ := windows.UTF16PtrFromString(r.URL.String())
		ok, _, e = winhttp.NewProc("WinHttpGetProxyForUrl").Call(session, uintptr(unsafe.Pointer(raw)), uintptr(unsafe.Pointer(&opt)), uintptr(unsafe.Pointer(&info)))
		if ok != 0 {
			defer freeString(info.Proxy)
			defer freeString(info.Bypass)
			return proxyRule(r.URL, windows.UTF16PtrToString(info.Proxy), windows.UTF16PtrToString(info.Bypass))
		}
		if cfg.PAC != nil {
			return nil, fmt.Errorf("PAC 解析失败：%w", e)
		}
	}
	return proxyRule(r.URL, windows.UTF16PtrToString(cfg.Proxy), windows.UTF16PtrToString(cfg.Bypass))
}
func httpClient(c settings) (*http.Client, error) {
	dial := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{DialContext: dial.DialContext, ResponseHeaderTimeout: 18 * time.Second, TLSHandshakeTimeout: 12 * time.Second, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 3, ForceAttemptHTTP2: true}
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
	return &http.Client{Transport: tr, Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 8 || !secureURL(r.URL.String()) {
			return errors.New("不安全的重定向")
		}
		return nil
	}}, nil
}
