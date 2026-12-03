package pixel

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

func TestFit(t *testing.T) {
	tests := []struct{ w, h, cols, rows, fw, fh int }{
		{1280, 800, 60, 20, 60, 37}, // width bound
		{800, 1280, 60, 20, 25, 40}, // height bound
		{100, 100, 10, 10, 10, 10},  // square
		{0, 10, 10, 10, 0, 0},       // empty image
		{1000, 1, 10, 10, 10, 1},    // never zero tall
		{1280, 800, 0, 20, 0, 0},    // no room
	}
	for _, tt := range tests {
		if fw, fh := Fit(tt.w, tt.h, tt.cols, tt.rows); fw != tt.fw || fh != tt.fh {
			t.Errorf("Fit(%d,%d,%d,%d) = %d,%d, want %d,%d", tt.w, tt.h, tt.cols, tt.rows, fw, fh, tt.fw, tt.fh)
		}
	}
}

// halves is a w×h image, black on the left half and white on the right.
func halves(w, h int, transparent bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{A: 0xff}
			if x >= w/2 {
				c = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			}
			if transparent {
				c.A = 0
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestReduce(t *testing.T) {
	g := Reduce(halves(40, 20, false), 4, 2)
	want := []float64{0, 0, 1, 1, 0, 0, 1, 1}
	for i, l := range g.L {
		if math.Abs(l-want[i]) > 1e-9 {
			t.Fatalf("L = %v, want %v", g.L, want)
		}
	}
	// Transparent pixels read as white, like a page background.
	if g := Reduce(halves(4, 4, true), 1, 1); math.Abs(g.L[0]-1) > 1e-9 {
		t.Fatalf("transparent = %v", g.L[0])
	}
	// RGBA (premultiplied) and other formats agree with NRGBA.
	rgba := image.NewRGBA(image.Rect(0, 0, 2, 1))
	rgba.Set(0, 0, color.NRGBA{R: 0x80, G: 0x40, B: 0x20, A: 0x80})
	rgba.Set(1, 0, color.White)
	gray := image.NewGray(image.Rect(0, 0, 2, 1))
	gray.SetGray(1, 0, color.Gray{Y: 0xff})
	if r := Reduce(rgba, 2, 1); r.L[1] != 1 || r.L[0] <= 0.5 || r.L[0] >= 1 {
		t.Fatalf("rgba = %v", r.L)
	}
	if r := Reduce(gray, 2, 1); r.L[0] != 0 || r.L[1] != 1 {
		t.Fatalf("gray = %v", r.L)
	}
	if r := Reduce(gray, 0, 1); r.W != 0 {
		t.Fatal("no size, no image")
	}
}

func TestScaleAndShade(t *testing.T) {
	g := Reduce(halves(40, 20, false), 4, 2).Scale(8, 4)
	if g.W != 8 || g.H != 4 || g.L[0] != 0 || g.L[7] < 0.999 {
		t.Fatalf("scaled = %+v", g)
	}
	if (Gray{}).Scale(3, 3).W != 0 {
		t.Fatal("an empty image scales to nothing")
	}
	dark, light := theme.Color{A: 0xff}, theme.Color{R: 0xf0, G: 0xf0, B: 0xf0, A: 0xff}
	shades := Shades(dark, light, 4)
	if len(shades) != 4 || shades[0] != dark || shades[3] != light {
		t.Fatalf("shades = %v", shades)
	}
	if len(Shades(dark, light, 1)) != PixelsPerCell {
		t.Fatal("at least two shades")
	}
	c := NewCanvas(8, 4)
	c.Shade(g, 0, 0, shades)
	if c.At(0, 0) != dark || c.At(7, 3) != light {
		t.Fatalf("shaded %v %v", c.At(0, 0), c.At(7, 3))
	}
	c.Shade(g, 0, 0, nil) // no shades, no paint
}

func TestProfileFor(t *testing.T) {
	if ProfileFor(config.Color256) != ANSI256 || ProfileFor(config.ColorTrue) != TrueColor {
		t.Fatal("color depths map to profiles")
	}
}

func BenchmarkReduceScreenshot(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		Reduce(img, 240, 150)
	}
}
