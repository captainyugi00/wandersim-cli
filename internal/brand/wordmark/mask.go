package wordmark

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// pointsPerInch makes a font size in points a size in pixels, as a
// canvas measures it.
const pointsPerInch = 72

// fixedOne is 1.0 in 26.6 fixed point.
const fixedOne = 1 << 6

func toFloat(x fixed.Int26_6) float64 { return float64(x) / fixedOne }

func toFixed(f float64) fixed.Int26_6 { return fixed.Int26_6(math.Round(f * fixedOne)) }

// face opens the spec's font at size pixels.
func (s Spec) face(size float64) (font.Face, error) {
	f, err := opentype.NewFace(s.font, &opentype.FaceOptions{Size: size, DPI: pointsPerInch, Hinting: font.HintingNone})
	if err != nil {
		return nil, fmt.Errorf("wordmark: %w", err)
	}
	return f, nil
}

// Raster is a word rasterized onto the cell grid: In[row*cols+col]
// reports whether the cell belongs to the word.
type Raster struct {
	Cols, Rows int
	In         []bool
}

// Rasterize draws word as the site does on its canvas: in the font,
// centered horizontally, its em box centered at Mask.CenterY of the
// height, as large as Mask.WidthFill of the width and Mask.HeightFill of
// the height allow. A cell belongs to the word when the alpha at its
// center pixel is above Mask.Threshold. Cells are Mask.CellW×CellH
// pixels, a terminal cell's shape.
func (s Spec) Rasterize(word string, cols, rows int) (Raster, error) {
	r := Raster{Cols: cols, Rows: rows, In: make([]bool, cols*rows)}
	if s.font == nil || cols <= 0 || rows <= 0 || word == "" {
		return r, nil
	}
	m := s.Mask
	w, h := float64(cols*m.CellW), float64(rows*m.CellH)
	probe, err := s.face(m.MeasureSize)
	if err != nil {
		return r, err
	}
	measured := toFloat(font.MeasureString(probe, word))
	_ = probe.Close()
	if measured <= 0 {
		return r, nil
	}
	size := min(m.MeasureSize*w*m.WidthFill/measured, m.HeightFill*h)
	face, err := s.face(size)
	if err != nil {
		return r, err
	}
	defer func() { _ = face.Close() }()
	// A canvas's "middle" baseline is the middle of the em box, which
	// splits the font size in the ratio of its ascent to its descent.
	met := face.Metrics()
	asc, desc := toFloat(met.Ascent), toFloat(met.Descent)
	emAsc := size * asc / (asc + desc)
	baseline := m.CenterY*h + (emAsc-(size-emAsc))/2
	width := toFloat(font.MeasureString(face, word))
	img := image.NewAlpha(image.Rect(0, 0, cols*m.CellW, rows*m.CellH))
	d := font.Drawer{
		Dst: img, Src: image.Opaque, Face: face,
		Dot: fixed.Point26_6{X: toFixed((w - width) / 2), Y: toFixed(baseline)},
	}
	d.DrawString(word)
	for row := range rows {
		py := row*m.CellH + m.CellH/2
		for col := range cols {
			r.In[row*cols+col] = img.AlphaAt(col*m.CellW+m.CellW/2, py).A > m.Threshold
		}
	}
	return r, nil
}

// String draws the raster as rows of on and off runes, for tests and
// review.
func (r Raster) String(on, off byte) string {
	b := make([]byte, 0, (r.Cols+1)*r.Rows)
	for row := range r.Rows {
		if row > 0 {
			b = append(b, '\n')
		}
		for col := range r.Cols {
			if r.In[row*r.Cols+col] {
				b = append(b, on)
			} else {
				b = append(b, off)
			}
		}
	}
	return string(b)
}
