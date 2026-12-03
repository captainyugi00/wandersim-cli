package pixel

import (
	"image/color"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Profile is the color depth the encoder writes.
type Profile uint8

// Profiles. ANSI256 maps every color to the nearest entry of the xterm
// 256-color palette, for terminals without truecolor.
const (
	TrueColor Profile = iota
	ANSI256
)

var profiles = enum.New[Profile]("color profile", "truecolor", "ansi256")

func (p Profile) String() string                { return profiles.Name(p) }
func (p Profile) Valid() bool                   { return profiles.Valid(p) }
func (p Profile) MarshalText() ([]byte, error)  { return []byte(p.String()), nil }
func (p *Profile) UnmarshalText(b []byte) error { return profiles.Unmarshal(p, b) }

// cellKey is everything that decides how one cell renders, so two
// frames can be compared cell by cell.
type cellKey struct {
	top, bot theme.Color
	text     textCell
}

// Encoder turns canvases into terminal lines. It keeps the previous
// frame and re-encodes only rows whose cells changed, so a mostly still
// world costs a comparison per cell, not a string per cell.
type Encoder struct {
	profile Profile
	half    string
	// solid is set when the half block is unavailable: cells then show
	// their upper pixel as background only.
	solid bool

	prev  []cellKey
	lines []string
	w     int
	dirty int

	fg, bg map[theme.Color]string
	b      strings.Builder
}

// NewEncoder returns an encoder writing profile colors and drawing pixel
// pairs with the half-block glyph.
func NewEncoder(p Profile, halfBlock string) *Encoder {
	return &Encoder{
		profile: p, half: halfBlock, solid: strings.TrimSpace(halfBlock) == "",
		fg: map[theme.Color]string{}, bg: map[theme.Color]string{},
	}
}

// Dirty is how many rows the last Encode re-encoded.
func (e *Encoder) Dirty() int { return e.dirty }

// Encode renders c as one line per cell row. The returned slice is owned
// by the encoder and valid until the next call.
func (e *Encoder) Encode(c *Canvas) []string {
	rows := c.Rows()
	n := c.w * rows
	if c.w != e.w || len(e.lines) != rows {
		// A new size invalidates every row.
		e.w = c.w
		e.prev = grow(e.prev, n)
		e.lines = make([]string, rows)
		e.dirty = rows
		for y := range rows {
			e.lines[y] = e.row(c, y)
		}
		return e.lines
	}
	e.dirty = 0
	for y := range rows {
		if e.rowChanged(c, y) {
			e.lines[y] = e.row(c, y)
			e.dirty++
		}
	}
	return e.lines
}

func (c *Canvas) key(x, cy int) cellKey {
	return cellKey{
		top:  c.px[cy*PixelsPerCell*c.w+x],
		bot:  c.px[(cy*PixelsPerCell+1)*c.w+x],
		text: c.text[cy*c.w+x],
	}
}

// rowChanged compares row y with the previous frame and records it.
func (e *Encoder) rowChanged(c *Canvas, y int) bool {
	changed := false
	for x := range c.w {
		k := c.key(x, y)
		if p := &e.prev[y*c.w+x]; *p != k {
			*p = k
			changed = true
		}
	}
	return changed
}

// row encodes cell row y, writing a color only when it differs from the
// one in effect.
func (e *Encoder) row(c *Canvas, y int) string {
	b := &e.b
	b.Reset()
	var fg, bg theme.Color
	haveFG, haveBG := false, false
	for x := range c.w {
		k := c.key(x, y)
		e.prev[y*c.w+x] = k
		var glyph string
		var wantFG, wantBG theme.Color
		needFG := true
		switch {
		case k.text.r != 0:
			wantFG, wantBG, glyph = k.text.fg, k.text.bg, string(k.text.r)
		case k.top == k.bot || e.solid:
			wantBG, glyph, needFG = k.top, " ", false
		default:
			wantFG, wantBG, glyph = k.top, k.bot, e.half
		}
		if needFG && (!haveFG || wantFG != fg) {
			b.WriteString(e.sgr(e.fg, wantFG, true))
			fg, haveFG = wantFG, true
		}
		if !haveBG || wantBG != bg {
			b.WriteString(e.sgr(e.bg, wantBG, false))
			bg, haveBG = wantBG, true
		}
		b.WriteString(glyph)
	}
	if c.w > 0 {
		b.WriteString(ansi.ResetStyle)
	}
	return b.String()
}

// sgr returns the cached escape sequence selecting col.
func (e *Encoder) sgr(cache map[theme.Color]string, col theme.Color, fore bool) string {
	if s, ok := cache[col]; ok {
		return s
	}
	var c color.Color = col
	if e.profile == ANSI256 {
		c = ansi.Convert256(col)
	}
	var s string
	if fore {
		s = ansi.NewStyle().ForegroundColor(c).String()
	} else {
		s = ansi.NewStyle().BackgroundColor(c).String()
	}
	cache[col] = s
	return s
}
