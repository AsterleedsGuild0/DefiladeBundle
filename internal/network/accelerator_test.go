package network

import (
	"strings"
	"testing"
)

func TestSteamGitHubMapping(t *testing.T) {
	for _, tc := range []struct {
		name, hosts string
		want        bool
	}{
		{"release", "\ufeff# Steam++ Start\r\n127.0.0.1 release-assets.githubusercontent.com\r\n# Steam++ End", true},
		{"aliases", "# Steam++ Start\n::1 example.org API.GITHUB.COM. # local", true},
		{"backup", "# Steam++ Backup Start\n127.0.0.1 github.com\n# Steam++ Backup End", false},
		{"other accelerator", "# Steam++ Start\n127.0.0.1 steamcommunity.com\n# Steam++ End\n127.0.0.1 github.com", false},
		{"comment", "# Steam++ Start\n# 127.0.0.1 github.com\n127.0.0.1 localhost # api.github.com", false},
		{"not loopback", "# Steam++ Start\n192.0.2.1 github.com", false},
		{"backup after start", "# Steam++ Start\n#Steam++ Backup Start\n127.0.0.1 github.com\n# Steam++ Backup End", false},
		{"outside block", "127.0.0.1 github.com\n# Steam++ Start\n#  Steam++ End\n::1 api.github.com", false},
		{"lookalike", "# Steam++ Start\n127.0.0.1 notgithub.com github.com.example", false},
		{"invalid zone", "# Steam++ Start\n::1%invalid github.com", false},
		{"active after backup", "# Steam++ Backup Start\n# Steam++ Backup End\n# Steam++ Start\n127.0.0.2 raw.githubusercontent.com", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := steamGitHubMapping(strings.NewReader(tc.hosts)); got != tc.want {
				t.Fatalf("detected = %t, want %t", got, tc.want)
			}
		})
	}
}
