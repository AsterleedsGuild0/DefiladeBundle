package main

import (
	"github.com/AsterleedsGuild0/DefiladeBundle"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/app"
)

var version, registryURL, packagesURL, registryRootB64 string

func main() {
	if version == "" {
		version = buildinfo.Development()
	}
	app.Run(version, registryURL, packagesURL, registryRootB64)
}
