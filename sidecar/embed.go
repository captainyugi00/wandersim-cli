// Package sidecar embeds the wreq sidecar's Python sources, so the CLI
// can run them without installing the package, and its hash-locked
// requirements, which `wandersim setup` installs (docs/adr/0007).
package sidecar

import (
	"embed"
	"io/fs"
)

//go:embed wreq_sidecar/*.py
var files embed.FS

// FS returns the embedded sources, rooted above the wreq_sidecar package.
func FS() fs.FS { return files }

//go:embed requirements.txt
var requirements []byte

// Requirements returns the pinned, hash-locked runtime dependencies
// (requirements.txt) that `wandersim setup` installs.
func Requirements() []byte { return requirements }
