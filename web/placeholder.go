//go:build !webapp

package web

import "embed"

//go:embed placeholder
var embedded embed.FS

const root = "placeholder"
