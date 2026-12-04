// Package wordmark ports the hero of wandersim.lol (its AsciiField) to
// the terminal: a field of glyphs that drifts in waves, a word drawn in
// dense glyphs in the site's font that a bright scramble edge sweeps
// in, cycling through the site's words, and the occasional glitch band.
// One terminal cell is one cell of the site's grid.
package wordmark

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/image/font/opentype"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

// File is the asset path of the wordmark spec.
const File = "wordmark.json"

// Mask sets how a word is rasterized into cells.
type Mask struct {
	// Font is the asset path of the TTF the word is drawn in.
	Font string `json:"font"`
	// CellW and CellH are the pixels of one cell when rasterizing; their
	// ratio is a terminal cell's.
	CellW int `json:"cell_w"`
	CellH int `json:"cell_h"`
	// MeasureSize is the font size the word is measured at.
	MeasureSize float64 `json:"measure_size"`
	// WidthFill and HeightFill cap the font size: the word spans at most
	// WidthFill of the width, and the size is at most HeightFill of the
	// height.
	WidthFill  float64 `json:"width_fill"`
	HeightFill float64 `json:"height_fill"`
	// CenterY is where the word's middle sits, as a share of the height.
	CenterY float64 `json:"center_y"`
	// Threshold is the alpha (of 255) above which a cell's center pixel
	// puts the cell in the word.
	Threshold uint8 `json:"threshold"`
}

// Timeline paces the words, in seconds.
type Timeline struct {
	// Delay is the pause before the first sweep.
	Delay float64 `json:"delay"`
	// Period is how long each word lasts; Sweep is how long its edge
	// takes to cross the width.
	Period float64 `json:"period"`
	Sweep  float64 `json:"sweep"`
	// Edge is the width, in columns, of the bright scramble edge.
	Edge float64 `json:"edge"`
}

// Wave is one sine term of the background field.
type Wave struct {
	Amp   float64 `json:"amp"`
	Warp  float64 `json:"warp"`
	Freq  float64 `json:"freq"`
	Cross float64 `json:"cross"`
	Drift float64 `json:"drift"`
	Speed float64 `json:"speed"`
}

// Field is the background: with x = X·col, y = Y·row and t in seconds,
//
//	s = Mid + A.Amp·sin(x + A.Warp·sin(A.Freq·y + A.Drift·t) + A.Speed·t)
//	        + B.Amp·sin(B.Freq·y − B.Warp·cos(B.Cross·x − B.Drift·t) − B.Speed·t)
//
// and a cell's intensity is Base + Gain·s^Power.
type Field struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Mid   float64 `json:"mid"`
	A     Wave    `json:"a"`
	B     Wave    `json:"b"`
	Base  float64 `json:"base"`
	Gain  float64 `json:"gain"`
	Power int     `json:"power"`
	// Rescramble is the chance a cell's glyph changes each frame.
	Rescramble float64 `json:"rescramble"`
}

// Word sets the intensities the word is written at.
type Word struct {
	// Level is a settled word cell's; EdgeLevel the scramble edge's.
	Level     float64 `json:"level"`
	EdgeLevel float64 `json:"edge_level"`
	// PreviewBase and PreviewSpread give the first word's dim preview
	// before its sweep reaches it: Base + Spread·random.
	PreviewBase   float64 `json:"preview_base"`
	PreviewSpread float64 `json:"preview_spread"`
}

// Glitch sets the bands that now and then shift sideways. Every range
// is min + spread·random; integer spreads are exclusive.
type Glitch struct {
	GapMin       float64 `json:"gap_min"`
	GapSpread    float64 `json:"gap_spread"`
	RowsMin      int     `json:"rows_min"`
	RowsSpread   int     `json:"rows_spread"`
	ShiftMin     int     `json:"shift_min"`
	ShiftSpread  int     `json:"shift_spread"`
	LengthMin    float64 `json:"length_min"`
	LengthSpread float64 `json:"length_spread"`
	// Boost multiplies the band's intensity; Noise is the chance a band
	// cell shows a random glyph instead.
	Boost float64 `json:"boost"`
	Noise float64 `json:"noise"`
}

// Spec is the hero's design, decoded from data.
type Spec struct {
	Source string   `json:"source"`
	Words  []string `json:"words"`
	// Glyphs is the glyph table; index 0 (a space) means empty.
	Glyphs string `json:"glyphs"`
	// Dense are the glyphs a word cell may keep.
	Dense string `json:"dense"`
	// FPS is the site's frame rate; per-frame chances are per site frame.
	FPS float64 `json:"fps"`
	// StillTime is the moment shown when motion is off.
	StillTime float64  `json:"still_time"`
	Mask      Mask     `json:"mask"`
	Timeline  Timeline `json:"timeline"`
	Field     Field    `json:"field"`
	Word      Word     `json:"word"`
	Glitch    Glitch   `json:"glitch"`
	// Levels is how many shades a cell's intensity is cut into; cells at
	// BoldLevel or above are bold, so the word reads without color.
	Levels    int `json:"levels"`
	BoldLevel int `json:"bold_level"`

	font *opentype.Font
}

// Spec errors.
var (
	ErrNoWords   = errors.New("no words")
	ErrGlyphs    = errors.New("glyph table must be ASCII, start with a space and hold more than one glyph")
	ErrDense     = errors.New("dense glyphs must be in the glyph table")
	ErrBadNumber = errors.New("out of range")
)

// Load decodes the spec and its font from fsys.
func Load(fsys fs.FS) (Spec, error) {
	var s Spec
	if err := assets.Decode(fsys, File, &s); err != nil {
		return Spec{}, fmt.Errorf("wordmark: %w", err)
	}
	if err := s.validate(); err != nil {
		return Spec{}, err
	}
	raw, err := fs.ReadFile(fsys, s.Mask.Font)
	if err != nil {
		return Spec{}, fmt.Errorf("wordmark: %w", err)
	}
	if s.font, err = opentype.Parse(raw); err != nil {
		return Spec{}, fmt.Errorf("wordmark: %s: %w", s.Mask.Font, err)
	}
	return s, nil
}

// asciiMax is the last ASCII code point.
const asciiMax = 0x7f

func (s Spec) validate() error {
	if len(s.Words) == 0 {
		return fmt.Errorf("wordmark: %w", ErrNoWords)
	}
	if len(s.Glyphs) < 2 || s.Glyphs[0] != ' ' {
		return fmt.Errorf("wordmark: %w", ErrGlyphs)
	}
	for _, r := range s.Glyphs + s.Dense {
		if r > asciiMax {
			return fmt.Errorf("wordmark: %w", ErrGlyphs)
		}
	}
	for i := range len(s.Dense) {
		if s.index(s.Dense[i]) <= 0 {
			return fmt.Errorf("wordmark: %w: %q", ErrDense, s.Dense[i])
		}
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"fps", s.FPS > 0},
		{"levels", s.Levels > 0 && s.BoldLevel >= 0},
		{"mask cell", s.Mask.CellW > 0 && s.Mask.CellH > 0},
		{"mask size", s.Mask.MeasureSize > 0},
		{"timeline", s.Timeline.Period > 0 && s.Timeline.Sweep > 0},
		{"field power", s.Field.Power >= 0},
		{"glitch spreads", s.Glitch.RowsSpread > 0 && s.Glitch.ShiftSpread > 0},
	}
	for _, c := range checks {
		if !c.ok {
			return fmt.Errorf("wordmark: %s %w", c.name, ErrBadNumber)
		}
	}
	return nil
}

// index is a glyph's index in the table, or -1.
func (s Spec) index(g byte) int {
	for i := range len(s.Glyphs) {
		if s.Glyphs[i] == g {
			return i
		}
	}
	return -1
}
