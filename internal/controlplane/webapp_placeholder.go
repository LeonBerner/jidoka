//go:build !webapp

package controlplane

import "embed"

//go:embed web/placeholder
var webAssets embed.FS

const webRoot = "web/placeholder"
