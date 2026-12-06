// Package app is the public entry point of the netrove binary.
//
// The community edition's main package is a one-line call to Main. Other
// editions build their own main package, fill in an ext.Registry, and call
// Main with it, so the core never has to import edition-specific code.
package app

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/netrove/netrove/internal/cli"
	"github.com/netrove/netrove/pkg/ext"
)

// Main runs the netrove command line with os.Args and returns the exit code.
// SIGINT and SIGTERM cancel the running command's context.
func Main(reg *ext.Registry) int {
	if reg == nil {
		reg = ext.Default()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Main(ctx, cli.DefaultEnv(reg), os.Args[1:])
}
