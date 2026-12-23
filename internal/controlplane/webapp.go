//go:build webapp

package controlplane

import "embed"

// The second pattern makes a build with no web app fail, because the first one accepts any file in web/dist.
//
//go:embed all:web/dist web/dist/index.html
var webAssets embed.FS

const webRoot = "web/dist"
