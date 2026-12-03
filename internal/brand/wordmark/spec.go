// Package wordmark renders the animated wandersim hero in the terminal:
// the word drawn in dense glyphs from a pixel font, shimmering over a
// scrambling field of light glyphs, with packets of light travelling
// along the rows, as on wandersim.lol.
package wordmark

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
)

// File is the asset path of the wordmark spec.
const File = "wordmark.json"

// pixelOn marks a lit pixel in a font row.
const pixelOn = '#'

// Span is an inclusive frame range.
type Span struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Padding is the field margin around the word, in cells.
type Padding struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Spec is the wordmark's design, decoded from data.
type Spec struct {
	Text          string  `json:"text"`
	LetterSpacing int     `json:"letter_spacing"`
	Padding       Padding `json:"padding"`
	// MaxScale caps how many cells one font pixel may grow to on wide
	// terminals.
	MaxScale     int     `json:"max_scale"`
	FieldDensity float64 `json:"field_density"`
	// HaloDensity replaces FieldDensity on the rows the word occupies,
	// so the noise thins out around the letters and they stay legible.
	HaloDensity  float64             `json:"halo_density"`
	CellPeriod   Span                `json:"cell_period"`
	WordPeriod   Span                `json:"word_period"`
	RevealFrames int                 `json:"reveal_frames"`
	Packets      int                 `json:"packets"`
	PacketLength int                 `json:"packet_length"`
	PacketSpeed  int                 `json:"packet_speed"`
	Seed         uint64              `json:"seed"`
	Font         map[string][]string `json:"font"`
}

// Spec errors.
var (
	ErrMissingLetter = errors.New("font has no letter")
	ErrRaggedLetter  = errors.New("letter rows differ in width")
	ErrLetterHeight  = errors.New("letters differ in height")
	ErrBadSpan       = errors.New("span min must be in 1..max")
)

// Load decodes the spec from fsys.
func Load(fsys fs.FS) (Spec, error) {
	raw, err := fs.ReadFile(fsys, File)
	if err != nil {
		return Spec{}, fmt.Errorf("wordmark: %w", err)
	}
	var s Spec
	if err := json.Unmarshal(raw, &s); err != nil {
		return Spec{}, fmt.Errorf("wordmark: %w", err)
	}
	return s, s.validate()
}

func (s Spec) validate() error {
	for _, sp := range []Span{s.CellPeriod, s.WordPeriod} {
		if sp.Min < 1 || sp.Max < sp.Min {
			return fmt.Errorf("wordmark: %w: %+v", ErrBadSpan, sp)
		}
	}
	return nil
}

// scaled lays out text and grows every pixel into a scale×scale block.
func (s Spec) scaled(scale int) ([][]bool, error) {
	base, err := s.mask()
	if err != nil || scale <= 1 {
		return base, err
	}
	out := make([][]bool, 0, len(base)*scale)
	for _, row := range base {
		wide := make([]bool, 0, len(row)*scale)
		for _, px := range row {
			for range scale {
				wide = append(wide, px)
			}
		}
		for range scale {
			out = append(out, wide)
		}
	}
	return out, nil
}

// baseWidth is the unscaled width of the laid-out text.
func (s Spec) baseWidth() (int, error) {
	m, err := s.mask()
	if err != nil {
		return 0, err
	}
	return len(m[0]), nil
}

// fitScale is the largest scale in 1..MaxScale whose art fits maxWidth.
func (s Spec) fitScale(maxWidth int) (int, error) {
	w, err := s.baseWidth()
	if err != nil {
		return 0, err
	}
	scale := 1
	for k := 2; k <= s.MaxScale; k++ {
		if w*k+2*s.Padding.X <= maxWidth {
			scale = k
		}
	}
	return scale, nil
}

// mask lays out text in the font as rows of lit pixels.
func (s Spec) mask() ([][]bool, error) {
	height := -1
	var rows [][]bool
	for i, r := range s.Text {
		letter, ok := s.Font[string(r)]
		if !ok {
			return nil, fmt.Errorf("wordmark: %w %q", ErrMissingLetter, r)
		}
		if height < 0 {
			height = len(letter)
			rows = make([][]bool, height)
		}
		if len(letter) != height {
			return nil, fmt.Errorf("wordmark: %w (%q)", ErrLetterHeight, r)
		}
		width := len(letter[0])
		for y, line := range letter {
			if len(line) != width {
				return nil, fmt.Errorf("wordmark: %w (%q)", ErrRaggedLetter, r)
			}
			if i > 0 {
				rows[y] = append(rows[y], make([]bool, s.LetterSpacing)...)
			}
			for _, px := range line {
				rows[y] = append(rows[y], px == pixelOn)
			}
		}
	}
	return rows, nil
}
