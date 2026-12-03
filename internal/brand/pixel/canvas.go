// Package pixel draws pixel art in the terminal: a canvas of theme
// colors, sprites decoded from embedded sheets, and an encoder that turns
// the canvas into half-block lines, two pixels per cell, re-encoding only
// the rows that changed since the last frame.
package pixel

import (
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// PixelsPerCell is how many pixel rows one terminal row shows.
const PixelsPerCell = 2

// textCell is a character drawn over the pixels of one cell. A zero
// rune means the cell shows its pixels.
type textCell struct {
	r      rune
	fg, bg theme.Color
}

// Canvas is a grid of pixels plus a layer of text cells on top. Its
// height is always a whole number of cells.
type Canvas struct {
	w, h int
	px   []theme.Color
	text []textCell
}

// NewCanvas returns a canvas of w×h pixels; h rounds up to whole cells.
func NewCanvas(w, h int) *Canvas {
	c := &Canvas{}
	c.Resize(w, h)
	return c
}

// Resize changes the canvas size, reusing its memory where it can. The
// contents are undefined until the next Clear.
func (c *Canvas) Resize(w, h int) {
	w, h = max(0, w), max(0, h)
	h += h % PixelsPerCell
	c.w, c.h = w, h
	c.px = grow(c.px, w*h)
	c.text = grow(c.text, w*h/PixelsPerCell)
}

func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// Width is the canvas width in pixels, which is also its width in cells.
func (c *Canvas) Width() int { return c.w }

// Height is the canvas height in pixels.
func (c *Canvas) Height() int { return c.h }

// Rows is the canvas height in cells.
func (c *Canvas) Rows() int { return c.h / PixelsPerCell }

// Clear paints every pixel bg and removes all text.
func (c *Canvas) Clear(bg theme.Color) {
	for i := range c.px {
		c.px[i] = bg
	}
	clear(c.text)
}

// In reports whether pixel x,y is on the canvas.
func (c *Canvas) In(x, y int) bool { return x >= 0 && y >= 0 && x < c.w && y < c.h }

// Set paints one pixel; pixels off the canvas are ignored.
func (c *Canvas) Set(x, y int, col theme.Color) {
	if c.In(x, y) {
		c.px[y*c.w+x] = col
	}
}

// At returns the pixel at x,y, or the zero color off the canvas.
func (c *Canvas) At(x, y int) theme.Color {
	if !c.In(x, y) {
		return theme.Color{}
	}
	return c.px[y*c.w+x]
}

// Fill paints a rectangle, clipped to the canvas.
func (c *Canvas) Fill(x, y, w, h int, col theme.Color) {
	x0, y0 := max(0, x), max(0, y)
	x1, y1 := min(c.w, x+w), min(c.h, y+h)
	for py := y0; py < y1; py++ {
		row := c.px[py*c.w : (py+1)*c.w]
		for px := x0; px < x1; px++ {
			row[px] = col
		}
	}
}

// Draw paints frame f with its top-left pixel at x,y. Paint maps the
// frame's roles to colors; transparent pixels keep what is below.
func (c *Canvas) Draw(f *Frame, x, y int, p Paint) {
	for fy := range f.H {
		py := y + fy
		if py < 0 || py >= c.h {
			continue
		}
		for fx := range f.W {
			role := f.px[fy*f.W+fx]
			if role == Transparent || int(role) >= len(p) {
				continue
			}
			c.Set(x+fx, py, p[role])
		}
	}
}

// Tile repeats frame f over the rectangle x,y,w,h, anchored at its
// top-left corner and clipped to it.
func (c *Canvas) Tile(f *Frame, x, y, w, h int, p Paint) {
	if f.W == 0 || f.H == 0 {
		return
	}
	for py := max(0, y); py < min(c.h, y+h); py++ {
		fy := (py - y) % f.H
		for px := max(0, x); px < min(c.w, x+w); px++ {
			role := f.px[fy*f.W+(px-x)%f.W]
			if role != Transparent && int(role) < len(p) {
				c.px[py*c.w+px] = p[role]
			}
		}
	}
}

// TextFree reports whether n cells from cx on row cy are on the canvas
// and carry no text yet, so labels can avoid covering each other.
func (c *Canvas) TextFree(cx, cy, n int) bool {
	if cy < 0 || cy >= c.Rows() || cx < 0 || cx+n > c.w {
		return false
	}
	for _, t := range c.text[cy*c.w+cx : cy*c.w+cx+n] {
		if t.r != 0 {
			return false
		}
	}
	return true
}

// Text writes s on cell row cy from cell column cx, one cell per rune,
// clipped to the canvas. Runes that are not one cell wide, and control
// characters, become spaces so the grid stays aligned. It returns the
// cells written.
func (c *Canvas) Text(cx, cy int, s string, fg, bg theme.Color) int {
	if cy < 0 || cy >= c.Rows() {
		return 0
	}
	n := 0
	for _, r := range s {
		x := cx + n
		n++
		if x < 0 {
			continue
		}
		if x >= c.w {
			break
		}
		if unicode.IsControl(r) || ansi.StringWidth(string(r)) != 1 {
			r = ' '
		}
		c.text[cy*c.w+x] = textCell{r: r, fg: fg, bg: bg}
	}
	return n
}
