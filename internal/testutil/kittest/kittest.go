// Package kittest builds brand kits for tests from the embedded themes
// and glyphs.
package kittest

import (
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// Themes are the shipped themes every view must render in.
var Themes = []theme.Name{"mono", "forest", "ember"}

// New returns a kit for the named theme with Unicode glyphs.
func New(tb testing.TB, name theme.Name) *kit.Kit {
	tb.Helper()
	themes, err := theme.Load(assets.FS(), theme.Dir, name)
	if err != nil {
		tb.Fatal(err)
	}
	reg, err := theme.NewRegistry(themes)
	if err != nil {
		tb.Fatal(err)
	}
	th, ok := reg.Get(name)
	if !ok {
		tb.Fatalf("no theme %q", name)
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	return kit.New(th, sets.Pick(true))
}
