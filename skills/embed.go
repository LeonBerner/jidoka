// Package skills puts the skills in this folder inside the jidoka binary, so
// every factory it installs or upgrades gets them.
package skills

import "embed"

// Files holds this folder. Only the files in a skill's folder are factory
// files: the README, this file and the plugin manifests in the dot folders
// stay out.
//
//go:embed *
var Files embed.FS
