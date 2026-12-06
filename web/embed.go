// Package web holds the management UI, embedded into the netrove binary.
//
// The UI's source is in ui/ (React and Vite); `npm run build` there writes
// the bundle to dist/, which is committed so that `go build` needs no Node.
// CI rebuilds it and fails when the committed bundle is out of date.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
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

// Handler serves the UI. Paths that are not files, such as /devices/core1,
// get index.html so the browser-side router can show them. Hashed assets
// are cached for a year; index.html is revalidated on every load so a new
// release takes effect at once.
func Handler() http.Handler {
	return handler(FS())
}

func handler(files fs.FS) http.Handler {
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(files, name); err == nil && !st.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				server.ServeHTTP(w, r)
				return
			}
			// A missing file with an extension is a real 404, not a page.
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		http.ServeFileFS(w, r, files, "index.html")
	})
}
