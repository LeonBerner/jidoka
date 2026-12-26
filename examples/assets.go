package examples

import "embed"

// Files has the configuration that tsune init writes, and the built-in factory files.
//
//go:embed config.yaml runner.yaml all:factory
var Files embed.FS
