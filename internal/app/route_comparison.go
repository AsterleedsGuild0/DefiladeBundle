package app

import (
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"net/http"
	"strings"
)

func proxyEnabled(c transport.Settings) bool {
	return c.Mode == transport.Custom || c.Mode == transport.System
}

// The configured route keeps its existing key for automatic download ranking.
// The extra direct row is diagnostic only; it can never bypass a saved proxy during installation.
func officialLabel(c transport.Settings) string {
	if proxyEnabled(c) {
		return transport.OfficialProxy
	}
	return transport.OfficialDirect
}

func importOfficialHistory(c *transport.Settings) {
	pair := c.Comparison
	if pair == nil {
		return
	}
	c.Comparison = nil
	if !proxyEnabled(*c) {
		return
	}
	if c.Timings == nil {
		c.Timings = make(map[string]transport.Measurement)
	}
	if legacy := legacyProbeTime(*c); !legacy.IsZero() {
		for key, m := range c.Timings {
			m.At = legacy
			c.Timings[key] = m
		}
	}
	merge := func(key string, m transport.Measurement) {
		if m.At.After(c.Timings[key].At) {
			c.Timings[key] = m
		}
		if m.At.After(c.TimingsAt) {
			c.TimingsAt = m.At
		}
	}
	merge(transport.Only+"/release", pair.Configured)
	merge(transport.OfficialDirect+"/release", pair.Direct)
}

func newDirectProbe(timeoutSeconds int) (*network, error) {
	direct, err := connect(transport.Settings{Mode: transport.Direct, Strategy: transport.Only, TimeoutSeconds: timeoutSeconds}, nil)
	if err != nil {
		return nil, err
	}
	redirect := direct.client.CheckRedirect
	direct.client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		host := strings.ToLower(r.URL.Hostname())
		if host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com") {
			return http.ErrUseLastResponse
		}
		return redirect(r, via)
	}
	return direct, nil
}
