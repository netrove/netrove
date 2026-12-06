// Package buildinfo exposes version information stamped in at build time.
package buildinfo

import (
	"runtime"
	"runtime/debug"
)

// These are set with -ldflags "-X github.com/netrove/netrove/internal/buildinfo.Version=..."
// by the Makefile and the Dockerfile.
var (
	Version   = "0.0.0-dev"
	Commit    = ""
	BuildDate = ""
)

// Info is a snapshot of the build metadata.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
}

// Get returns the build metadata, falling back to the VCS information that
// the Go toolchain embeds when the ldflags were not set (e.g. `go run`).
func Get() Info {
	info := Info{Version: Version, Commit: Commit, BuildDate: BuildDate, GoVersion: runtime.Version()}
	if info.Commit == "" || info.BuildDate == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if info.Commit == "" && len(s.Value) >= 7 {
						info.Commit = s.Value[:7]
					}
				case "vcs.time":
					if info.BuildDate == "" {
						info.BuildDate = s.Value
					}
				}
			}
		}
	}
	if info.Commit == "" {
		info.Commit = "unknown"
	}
	if info.BuildDate == "" {
		info.BuildDate = "unknown"
	}
	return info
}
