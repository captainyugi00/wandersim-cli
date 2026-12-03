// Package theme loads the wandersim palettes from embedded data and
// resolves them into flat, opaque terminal colors.
package theme

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
)

// Color is an sRGB color with alpha.
type Color struct{ R, G, B, A uint8 }

const (
	opaque    = 0xff
	opaqueHex = "ff"
	hexPrefix = "#"
	shortRGB  = 3 // #rgb
	longRGB   = 6 // #rrggbb
	longRGBA  = 8 // #rrggbbaa
)

// ErrBadColor reports an unparsable hex color.
var ErrBadColor = errors.New("color must be #rgb, #rrggbb or #rrggbbaa")

// ParseHex parses #rgb, #rrggbb or #rrggbbaa.
func ParseHex(s string) (Color, error) {
	h, ok := strings.CutPrefix(s, hexPrefix)
	if !ok {
		return Color{}, fmt.Errorf("%w: %q", ErrBadColor, s)
	}
	if len(h) == shortRGB {
		var b strings.Builder
		for _, r := range h {
			b.WriteRune(r)
			b.WriteRune(r)
		}
		h = b.String()
	}
	if len(h) == longRGB {
		h += opaqueHex
	}
	if len(h) != longRGBA {
		return Color{}, fmt.Errorf("%w: %q", ErrBadColor, s)
	}
	b, err := hex.DecodeString(h)
	if err != nil {
		return Color{}, fmt.Errorf("%w: %q", ErrBadColor, s)
	}
	return Color{R: b[0], G: b[1], B: b[2], A: b[3]}, nil
}

// Hex renders the color as #rrggbb, ignoring alpha.
func (c Color) Hex() string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Opaque reports whether the color has no transparency.
func (c Color) Opaque() bool { return c.A == opaque }

// Over composites c over an opaque background, as CSS does when a
// translucent border is drawn on the page background.
func (c Color) Over(bg Color) Color {
	a := float64(c.A) / opaque
	mix := func(fg, bg uint8) uint8 { return channel(float64(fg)*a + float64(bg)*(1-a)) }
	return Color{R: mix(c.R, bg.R), G: mix(c.G, bg.G), B: mix(c.B, bg.B), A: opaque}
}

// Mix linearly interpolates from c to o by t in [0, 1]; animations use it
// to fade between tokens.
func (c Color) Mix(o Color, t float64) Color {
	t = max(0, min(1, t))
	lerp := func(a, b uint8) uint8 { return channel(float64(a) + (float64(b)-float64(a))*t) }
	return Color{R: lerp(c.R, o.R), G: lerp(c.G, o.G), B: lerp(c.B, o.B), A: lerp(c.A, o.A)}
}

// channel rounds and clamps a float to a color channel.
func channel(x float64) uint8 {
	return uint8(math.Round(max(0, min(opaque, x))))
}

// colorScale widens an 8-bit channel to the 16-bit range color.Color uses.
const colorScale = 0x101

// RGBA implements color.Color, so a theme color can be passed to any
// renderer without a lossy hex round trip.
func (c Color) RGBA() (r, g, b, a uint32) {
	return uint32(c.R) * colorScale, uint32(c.G) * colorScale, uint32(c.B) * colorScale, uint32(c.A) * colorScale
}
