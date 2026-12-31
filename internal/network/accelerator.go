package network

import (
	"bufio"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SteamAcceleratesGitHub reports a hosts mapping, not whether Steam++ is running.
func SteamAcceleratesGitHub() bool {
	path := "/etc/hosts"
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			return false
		}
		path = filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return steamGitHubMapping(f)
}

func steamGitHubMapping(r io.Reader) bool {
	s := bufio.NewScanner(r)
	active := false
	for s.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(s.Text(), "\ufeff"))
		if comment, ok := strings.CutPrefix(line, "#"); ok {
			// Backups can contain intact loopback mappings after acceleration stops.
			switch strings.TrimSpace(comment) {
			case "Steam++ Start":
				active = true
			case "Steam++ End", "Steam++ Backup Start", "Steam++ Backup End":
				active = false
			}
			continue
		}
		if !active {
			continue
		}
		entry, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		if len(fields) < 2 {
			continue
		}
		for _, host := range fields[1:] {
			switch strings.ToLower(strings.TrimSuffix(host, ".")) {
			case "github.com", "api.github.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				if addr, err := netip.ParseAddr(fields[0]); err == nil && addr.Zone() == "" && addr.IsLoopback() {
					return true
				}
			}
		}
	}
	return false
}
