package main

import (
	"net/url"
	"testing"
)

func TestProxyRule(t *testing.T) {
	target, _ := url.Parse("https://api.github.com")
	p, e := proxyRule(target, "http=proxy:80;https=proxy:443", "localhost")
	must(t, e)
	if p.Host != "proxy:443" {
		t.Fatal(p)
	}
	p, e = proxyRule(target, "proxy:80", "*.github.com")
	must(t, e)
	if p != nil {
		t.Fatal(p)
	}
}
