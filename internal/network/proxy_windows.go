package network

import (
	"fmt"
	"golang.org/x/sys/windows"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unsafe"
)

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
