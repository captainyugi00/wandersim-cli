// Package sidecar embeds the wreq sidecar's Python sources, so the CLI
// can run them without installing the package: only Python and wreq are
// needed on the machine.
package sidecar

import (
	"embed"
	"io/fs"
)

//go:embed wreq_sidecar/*.py
var files embed.FS

// FS returns the embedded sources, rooted above the wreq_sidecar package.
func FS() fs.FS { return files }
