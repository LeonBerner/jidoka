// Package web embeds the web app that the control plane serves.
package web

import "io/fs"

// Files returns the web app with index.html at its root.
func Files() fs.FS {
	files, err := fs.Sub(embedded, root)
	if err != nil {
		panic(err)
	}
	return files
}
