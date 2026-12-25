//go:build webapp

package web

import "embed"

// The second pattern makes a build with no web app fail, because the first one accepts any file in dist.
//
//go:embed all:dist dist/index.html
var embedded embed.FS

const root = "dist"
