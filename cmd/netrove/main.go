// Command netrove is the single Netrove binary: control plane, collector
// node and CLI client.
package main

import (
	"os"

	"github.com/netrove/netrove/pkg/app"
	"github.com/netrove/netrove/pkg/ext"
)

func main() {
	os.Exit(app.Main(ext.Default()))
}
