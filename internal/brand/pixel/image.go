package pixel

import (
	"image"
	"image/color"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// Gray is a photo reduced to luminance, such as a page screenshot. It is
// drawn in theme shades (see Shades), so it reads in the brand's palette
// rather than its own.
type Gray struct {
	W, H int
	// L holds W×H luminance values in [0, 1], row by row.
	L []float64
}

// Fit returns the largest pixel size, keeping the aspect ratio of a w×h
// source, that shows within cols columns and rows cell rows. A cell is
// about twice as tall as wide and shows two pixels, so pixels come out
// roughly square.
func Fit(w, h, cols, rows int) (int, int) {
	if w <= 0 || h <= 0 || cols <= 0 || rows <= 0 {
		return 0, 0
	}
	fw, fh := cols, rows*PixelsPerCell
	if w*fh > h*fw {
		fh = max(1, h*fw/w)
	} else {
		fw = max(1, w*fh/h)
	}
	return fw, fh
}

// Reduce averages img down to w×h luminance pixels (a box filter).
// Transparent pixels count as white, like a page background.
func Reduce(img image.Image, w, h int) Gray {
	b := img.Bounds()
	if w <= 0 || h <= 0 || b.Empty() {
		return Gray{}
	}
	g := Gray{W: w, H: h, L: make([]float64, w*h)}
	lum := lumaOf(img)
	for y := range h {
		y0, y1 := span(b.Min.Y, b.Dy(), y, h)
		for x := range w {
			x0, x1 := span(b.Min.X, b.Dx(), x, w)
			var sum float64
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					sum += lum(px, py)
				}
			}
			g.L[y*w+x] = sum / float64((y1-y0)*(x1-x0))
		}
	}
	return g
}

// span is the source range that output pixel i of n covers.
func span(origin, size, i, n int) (int, int) {
	lo, hi := origin+i*size/n, origin+(i+1)*size/n
	return lo, max(hi, lo+1)
}

// Scale resamples g to w×h pixels (nearest neighbour): cheap, for
// fitting a reduced image to a pane.
func (g Gray) Scale(w, h int) Gray {
	if w <= 0 || h <= 0 || g.W == 0 || g.H == 0 {
		return Gray{}
	}
	out := Gray{W: w, H: h, L: make([]float64, w*h)}
	for y := range h {
		sy := y * g.H / h
		for x := range w {
			out.L[y*w+x] = g.L[sy*g.W+x*g.W/w]
		}
	}
	return out
}

// Luminance weights (Rec. 709) and channel ranges.
const (
	lumaR         = 0.2126
	lumaG         = 0.7152
	lumaB         = 0.0722
	maxChannel    = 0xffff
	maxByte       = 0xff
	bytesPerPixel = 4
	alphaByte     = 3
)

// lumaOf returns a luminance reader for img. It reads the pixel bytes of
// the formats PNG decoding produces directly, several times faster than
// going through color.Color for every pixel.
func lumaOf(img image.Image) func(x, y int) float64 {
	read := func(pix []byte, stride int, rect image.Rectangle, premultiplied bool) func(x, y int) float64 {
		return func(x, y int) float64 {
			i := (y-rect.Min.Y)*stride + (x-rect.Min.X)*bytesPerPixel
			p := pix[i : i+bytesPerPixel : i+bytesPerPixel]
			a := float64(p[alphaByte])
			l := lumaR*float64(p[0]) + lumaG*float64(p[1]) + lumaB*float64(p[2])
			if premultiplied {
				return (l + maxByte - a) / maxByte
			}
			return (l*a + maxByte*(maxByte-a)) / (maxByte * maxByte)
		}
	}
	switch m := img.(type) {
	case *image.RGBA:
		return read(m.Pix, m.Stride, m.Rect, true)
	case *image.NRGBA:
		return read(m.Pix, m.Stride, m.Rect, false)
	default:
		return func(x, y int) float64 { return Luminance(img.At(x, y)) }
	}
}

// Luminance composites c over white and returns its luma, in [0, 1].
func Luminance(c color.Color) float64 {
	r, g, b, a := c.RGBA()
	l := lumaR*float64(r) + lumaG*float64(g) + lumaB*float64(b)
	return (l + maxChannel - float64(a)) / maxChannel
}

// Shades returns steps colors from dark to light, for Shade.
func Shades(dark, light theme.Color, steps int) []theme.Color {
	steps = max(steps, PixelsPerCell)
	out := make([]theme.Color, steps)
	for i := range out {
		out[i] = dark.Mix(light, float64(i)/float64(steps-1))
	}
	return out
}

// Shade paints g with its top-left pixel at x,y, each pixel the shade
// nearest its luminance.
func (c *Canvas) Shade(g Gray, x, y int, shades []theme.Color) {
	if len(shades) == 0 {
		return
	}
	last := float64(len(shades) - 1)
	for py := range g.H {
		for px := range g.W {
			i := int(g.L[py*g.W+px]*last + half)
			c.Set(x+px, y+py, shades[min(len(shades)-1, max(0, i))])
		}
	}
}

// half rounds a luminance to the nearest shade.
const half = 0.5

// ProfileFor maps a configured color depth to the encoder's profile.
func ProfileFor(d config.ColorDepth) Profile {
	switch d {
	case config.Color256:
		return ANSI256
	case config.ColorTrue:
		return TrueColor
	}
	return TrueColor
}
