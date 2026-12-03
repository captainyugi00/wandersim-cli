// Package assets embeds the CLI's content: themes, glyphs, sprites and
// fixtures (docs/adr/0003). Code decodes these files into typed structs;
// it never repeats their values as literals.
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:data
var embedded embed.FS

// dataRoot is the embedded directory every asset path is relative to.
const dataRoot = "data"

// FS returns the asset tree rooted at data/.
func FS() fs.FS {
	sub, err := fs.Sub(embedded, dataRoot)
	if err != nil {
		// fs.Sub only fails on an invalid path literal: a build bug.
		panic(err)
	}
	return sub
}
