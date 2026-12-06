// Package web holds the built web UI, embedded into the netrove binary.
//
// The UI is developed separately and its build output is placed in dist/.
// Until the UI lands, dist/ contains a placeholder page.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the UI's static files rooted at dist/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is embedded at compile time; this cannot fail.
	}
	return sub
}
