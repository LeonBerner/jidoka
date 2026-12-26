// Package skills puts the skills in this folder inside the tsune binary, so
// every factory that does not replace them has them.
package skills

import "embed"

// Files holds this folder. Only the files in a skill's folder are factory
// files: the README and this file stay out.
//
//go:embed *
var Files embed.FS
