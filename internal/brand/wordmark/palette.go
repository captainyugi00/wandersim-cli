package wordmark

import (
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// Palette holds one escape sequence per level: the theme's foreground
// mixed into its background by level/Levels, as the site draws each
// glyph at that alpha. Levels at BoldLevel and above are bold too, so
// the word still reads when the terminal shows no color. Build it once
// per theme.
type Palette struct {
	open  [][]byte
	reset []byte
}

// NewPalette builds the shades of th for spec.
func NewPalette(spec Spec, th theme.Theme) *Palette {
	bg, fg := th.Color(theme.Background), th.Color(theme.Foreground)
	p := &Palette{open: make([][]byte, spec.Levels+1), reset: []byte(ansi.ResetStyle)}
	for lv := 1; lv <= spec.Levels; lv++ {
		st := ansi.Style{}.ForegroundColor(bg.Mix(fg, float64(lv)/float64(spec.Levels)))
		if lv >= spec.BoldLevel {
			st = st.Bold()
		}
		p.open[lv] = []byte(st.String())
	}
	return p
}
