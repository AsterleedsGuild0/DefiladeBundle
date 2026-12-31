package network

import (
	"net/url"
	"testing"
)

func TestProxyRule(t *testing.T) {
	target, _ := url.Parse("https://api.github.com")
	p, e := proxyRule(target, "http=proxy:80;https=proxy:443", "localhost")
	if e != nil {
		t.Fatal(e)
	}
	if p.Host != "proxy:443" {
		t.Fatal(p)
	}
	p, e = proxyRule(target, "proxy:80", "*.github.com")
	if e != nil {
		t.Fatal(e)
	}
	if p != nil {
		t.Fatal(p)
	}
}
