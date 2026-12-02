package examples

import "embed"

// Files contains the configuration and starter factory installed by jidoka init.
//
//go:embed config.yaml runner.yaml all:factory
var Files embed.FS
