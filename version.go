package buildinfo

import (
	_ "embed"
	"golang.org/x/mod/semver"
	"strings"
)

//go:embed VERSION
var base string

func Development() string {
	v := "v" + strings.TrimSpace(base)
	if !semver.IsValid(v) || semver.Canonical(v) != v || semver.Prerelease(v) != "" {
		panic("VERSION 必须为 主版本.次版本.补丁")
	}
	return v + "-dev"
}
