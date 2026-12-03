// Package buildinfo exposes version metadata stamped at link time.
//
// Values are injected with -ldflags "-X" by the Makefile and release
// pipeline; the zero values below describe a local development build.
package buildinfo

import "fmt"

// Stamped at link time. Do not reference these directly outside this
// package: use [Get] so callers depend on the typed [Info] value.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
	// release is "true" only in binaries built by the release pipeline
	// (.goreleaser.yaml); everything else is a development build.
	release = "false"
)

// releaseStamp is the value of release in release builds.
const releaseStamp = "true"

// Info describes the running binary.
type Info struct {
	Version string
	Commit  string
	Date    string
	// Released is true for binaries published on GitHub Releases. Only
	// they check for updates.
	Released bool
}

// Get returns the build metadata of the running binary.
func Get() Info {
	return Info{Version: version, Commit: commit, Date: date, Released: release == releaseStamp}
}

// String renders the info on one line, e.g. "dev (none, unknown)".
func (i Info) String() string {
	return fmt.Sprintf("%s (%s, %s)", i.Version, i.Commit, i.Date)
}
