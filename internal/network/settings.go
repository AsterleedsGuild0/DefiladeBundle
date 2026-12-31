package network

import (
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"net/url"
	"time"
)

const Only = "GitHub 官方"
const OfficialDirect = "GitHub 官方（直连）"
const OfficialProxy = "GitHub 官方（代理）"
const First = "官方优先"
const Automatic = "自动选择"

//go:embed mirrors.json
var BuiltinMirrors []byte

type Endpoint struct {
	Consent      string `json:",omitempty"`
	Address      string
	Disabled     bool
	Name         string
	Raw, Release bool
}
type Settings struct {
	Game, Mode, Proxy, User, Strategy string
	Password                          string `json:"-"`
	Token                             string `json:"-"`
	Sources                           []Endpoint
	RegistryDisabled                  bool
	Mirrors                           []Endpoint `json:"-"`
	Theme                             string
	CheckUpdates                      bool
	NetworkVersion                    int
	TimeoutSeconds                    int
	Timings                           map[string]Measurement
	TimingsAt                         time.Time                `json:",omitzero"`
	Downloads                         map[string]Measurement   `json:",omitempty"`
	History                           map[string][]Measurement `json:",omitempty"`
	Deep                              map[string]Measurement   `json:",omitempty"`
	Comparison                        *RouteComparison         `json:",omitempty"`
}

func (c *Settings) ClearTimings() {
	c.Timings = nil
	c.TimingsAt = time.Time{}
	c.Downloads = nil
	c.History = nil
	c.Deep = nil
	c.Comparison = nil
}

func (c Settings) SecretKey() string { return "proxy-" + storage.Digest([]byte(c.Proxy+"\x00"+c.User)) }

func SecureURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}
func ParseMirrors(b []byte) ([]Endpoint, error) {
	var list struct {
		Mirrors []struct {
			Name, Prefix string
			Release, Raw bool
		}
	}
	if json.Unmarshal(b, &list) != nil || len(list.Mirrors) < 1 || len(list.Mirrors) > 12 {
		return nil, errors.New("镜像清单无效")
	}
	seen := map[string]bool{Only: true, OfficialDirect: true, OfficialProxy: true, First: true, Automatic: true}
	var out []Endpoint
	for _, m := range list.Mirrors {
		u, e := url.Parse(m.Prefix)
		if e != nil || !SecureURL(m.Prefix) || u.RawQuery != "" || u.Path != "/" || m.Name == "" || seen[m.Name] || (!m.Release && !m.Raw) {
			return nil, errors.New("镜像地址或名称无效")
		}
		seen[m.Name] = true
		out = append(out, Endpoint{Name: m.Name, Address: m.Prefix, Raw: m.Raw, Release: m.Release})
	}
	return out, nil
}

const DefaultTimeout = 10

func (c Settings) Timeout() time.Duration {
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 600 {
		return DefaultTimeout * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// RouteComparison is read once when importing the former comparison panel's history.
type RouteComparison struct {
	Configured, Direct Measurement
}

type Measurement struct {
	At        time.Time `json:",omitzero"`
	MS        int64
	Err       string
	Bytes     int64  `json:",omitempty"`
	ElapsedNS int64  `json:",omitempty"`
	Phases    Phases `json:",omitzero"`
}

func (e Endpoint) ConsentKey() string {
	return storage.Digest([]byte("custom-source-v1\x00" + e.Address))
}
func (e Endpoint) Trusted() bool { return !e.Disabled && e.Consent == e.ConsentKey() }
