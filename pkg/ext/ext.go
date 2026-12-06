// Package ext defines the extension points of the Netrove core.
//
// The core never imports edition-specific code. Instead, an alternative main
// package (such as Netrove Enterprise) fills in a Registry before calling
// app.Main. Everything in this package is a public, versioned contract:
// change it only in a backwards-compatible way within a minor release.
package ext

import "net/http"

// Registry collects the extensions active in a binary.
type Registry struct {
	// Edition is the product edition reported in logs and version output,
	// such as "community" or "enterprise".
	Edition string

	// HTTPMiddleware wraps the control plane's HTTP handler, outermost first.
	HTTPMiddleware []func(http.Handler) http.Handler

	// Routes lets an extension register additional HTTP routes on the
	// control plane's mux. Patterns use net/http ServeMux syntax.
	Routes []func(mux *http.ServeMux)
}

// Default returns the registry for the open-source community edition.
func Default() *Registry {
	return &Registry{Edition: "community"}
}
