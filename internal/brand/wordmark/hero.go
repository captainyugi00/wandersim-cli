package wordmark

import (
	"math"
)

// Rand is the hero's source of randomness, as Math.random on the site.
// Tests inject a seeded one.
type Rand interface{ Float64() float64 }

// glitch is a band of rows shown shifted sideways for a moment.
type glitch struct {
	top, bottom, shift int
	until, next        float64
	armed              bool
}

// Hero is the animated field. Step computes a frame for a moment and
// Lines or Plain read it, so a UI computes frames on ticks and renders
// the last one as often as it likes. Buffers are kept between frames:
// a frame allocates only its row strings. A Hero is not safe for
// concurrent use.
type Hero struct {
	spec       Spec
	rng        Rand
	cols, rows int
	dense      []uint8
	// masks are the dense glyph of each word cell (0 off the word), per
	// word, for the current size.
	masks map[string][]uint8
	// field is each cell's background glyph.
	field []uint8
	// level and glyph are the brightest write to each cell this frame.
	level []float64
	glyph []uint8
	// shown and shade are what each cell displays after the glitch.
	shown []uint8
	shade []uint8
	// waveA is a row's inner term, waveB a column's.
	waveA, waveB []float64
	frame        int64
	stepped      bool
	glitch       glitch
	err          error
	lines        []string
	buf          []byte
}

// New returns a hero for spec drawing its randomness from rng.
func New(spec Spec, rng Rand) *Hero {
	h := &Hero{spec: spec, rng: rng, masks: map[string][]uint8{}}
	for i := range len(spec.Dense) {
		h.dense = append(h.dense, uint8(spec.index(spec.Dense[i]))) //nolint:gosec // validated: an index in the glyph table, < 128
	}
	return h
}

// Spec is the hero's design.
func (h *Hero) Spec() Spec { return h.spec }

// Size is the grid in cells.
func (h *Hero) Size() (cols, rows int) { return h.cols, h.rows }

// Err is the last error rasterizing a word; the word is then left out.
func (h *Hero) Err() error { return h.err }

// Resize sets the grid. Masks are rebuilt for the new size as words
// need them; the field keeps its glyphs where the grids overlap.
func (h *Hero) Resize(cols, rows int) {
	cols, rows = max(0, cols), max(0, rows)
	if cols == h.cols && rows == h.rows {
		return
	}
	n := cols * rows
	old, oldCols := h.field, h.cols
	h.field = make([]uint8, n)
	for r := range rows {
		for c := range cols {
			if c < oldCols && r*oldCols+c < len(old) {
				h.field[r*cols+c] = old[r*oldCols+c]
			} else {
				h.field[r*cols+c] = h.randGlyph()
			}
		}
	}
	h.cols, h.rows = cols, rows
	h.level, h.glyph = make([]float64, n), make([]uint8, n)
	h.shown, h.shade = make([]uint8, n), make([]uint8, n)
	h.waveA, h.waveB = make([]float64, rows*waveTerms), make([]float64, cols*waveTerms)
	h.lines = make([]string, rows)
	clear(h.masks)
}

// random is a float in [0, 1).
func (h *Hero) random() float64 { return h.rng.Float64() }

// randInt is an int in [0, n).
func (h *Hero) randInt(n int) int { return int(h.random() * float64(n)) }

// randGlyph is a random non-empty glyph index.
func (h *Hero) randGlyph() uint8 {
	return uint8(1 + h.randInt(len(h.spec.Glyphs)-1)) //nolint:gosec // < len(Glyphs) ≤ 128
}

// mask is word's dense glyph per cell at the current size.
func (h *Hero) mask(word string) []uint8 {
	if m, ok := h.masks[word]; ok {
		return m
	}
	m := make([]uint8, h.cols*h.rows)
	r, err := h.spec.Rasterize(word, h.cols, h.rows)
	if err != nil {
		h.err = err
	}
	for i, in := range r.In {
		if in {
			m[i] = h.dense[h.randInt(len(h.dense))]
		}
	}
	h.masks[word] = m
	return m
}

// write keeps the brightest glyph written to cell i.
func (h *Hero) write(i int, v float64, g uint8) {
	if v > h.level[i] {
		h.level[i], h.glyph[i] = v, g
	}
}

// Step computes the frame at t seconds.
func (h *Hero) Step(t float64) {
	if h.cols == 0 || h.rows == 0 {
		return
	}
	h.rescramble(t)
	clear(h.level)
	clear(h.glyph)
	h.background(t)
	h.words(t)
	h.compose(t)
}

// rescramble re-randomizes field glyphs: each with the spec's chance
// per site frame elapsed since the last step.
func (h *Hero) rescramble(t float64) {
	frame := int64(math.Floor(t * h.spec.FPS))
	elapsed := frame - h.frame
	h.frame = frame
	if !h.stepped {
		h.stepped = true
		return
	}
	if elapsed <= 0 {
		return
	}
	p := 1 - math.Pow(1-h.spec.Field.Rescramble, float64(elapsed))
	for i := range h.field {
		if h.random() < p {
			h.field[i] = h.randGlyph()
		}
	}
}

// Wave terms per row and column. Both of the field's sines split into a
// row part and a column part, sin(u ± v) = sin u·cos v ± cos u·sin v,
// so a frame takes trigonometry per row and column, not per cell.
const (
	sinA = iota // sin, cos of A's row phase; of x for columns
	cosA
	sinB // sin, cos of B's row phase; of B's column warp
	cosB
	waveTerms
)

// background writes the wave field.
func (h *Hero) background(t float64) {
	f := h.spec.Field
	for r := range h.rows {
		y := f.Y * float64(r)
		a := f.A.Warp*math.Sin(f.A.Freq*y+f.A.Drift*t) + f.A.Speed*t
		b := f.B.Freq*y - f.B.Speed*t
		w := h.waveA[r*waveTerms:]
		w[sinA], w[cosA] = math.Sincos(a)
		w[sinB], w[cosB] = math.Sincos(b)
	}
	for c := range h.cols {
		x := f.X * float64(c)
		b := f.B.Warp * math.Cos(f.B.Cross*x-f.B.Drift*t)
		w := h.waveB[c*waveTerms:]
		w[sinA], w[cosA] = math.Sincos(x)
		w[sinB], w[cosB] = math.Sincos(b)
	}
	for r := range h.rows {
		wr := h.waveA[r*waveTerms : (r+1)*waveTerms]
		for c := range h.cols {
			wc := h.waveB[c*waveTerms : (c+1)*waveTerms]
			// A: sin(x + phase); B: sin(phase − warp).
			s := f.Mid +
				f.A.Amp*(wc[sinA]*wr[cosA]+wc[cosA]*wr[sinA]) +
				f.B.Amp*(wr[sinB]*wc[cosB]-wr[cosB]*wc[sinB])
			a := 1.0
			for range f.Power {
				a *= s
			}
			i := r*h.cols + c
			h.write(i, f.Base+f.Gain*a, h.field[i])
		}
	}
}

// words writes the previous word where the sweep has not reached yet,
// and the current one behind its scramble edge.
func (h *Hero) words(t float64) {
	tl, w, words := h.spec.Timeline, h.spec.Word, h.spec.Words
	f := max(0, t-tl.Delay)
	p := int(math.Floor(f / tl.Period))
	k := (f - tl.Period*float64(p)) * float64(h.cols) / tl.Sweep
	if p > 0 {
		prev := h.mask(words[(p-1)%len(words)])
		for i, g := range prev {
			if g != 0 && float64(i%h.cols) > k {
				h.write(i, w.Level, g)
			}
		}
	}
	cur := h.mask(words[p%len(words)])
	for i, g := range cur {
		if g == 0 {
			continue
		}
		col := float64(i % h.cols)
		switch {
		case col > k:
			if p == 0 {
				h.write(i, w.PreviewBase+w.PreviewSpread*h.random(), h.randGlyph())
			}
		case col > k-tl.Edge:
			h.write(i, w.EdgeLevel, h.randGlyph())
		default:
			h.write(i, w.Level, g)
		}
	}
}

// compose applies the glitch band and cuts intensities into levels.
func (h *Hero) compose(t float64) {
	gl := h.spec.Glitch
	h.updateGlitch(t)
	active := t < h.glitch.until
	for r := range h.rows {
		band := active && r >= h.glitch.top && r <= h.glitch.bottom
		for c := range h.cols {
			i := r*h.cols + c
			v, g := h.level[i], h.glyph[i]
			if band {
				src := r*h.cols + min(h.cols-1, max(0, c-h.glitch.shift))
				v, g = h.level[src]*gl.Boost, h.glyph[src]
				if h.random() < gl.Noise {
					g = h.randGlyph()
				}
			}
			lv := min(h.spec.Levels, max(0, int(math.Floor(v*float64(h.spec.Levels)))))
			if lv == 0 || g == 0 {
				h.shown[i], h.shade[i] = 0, 0
				continue
			}
			h.shown[i], h.shade[i] = g, uint8(lv) //nolint:gosec // lv ≤ Levels, validated small
		}
	}
}

// updateGlitch starts a new band when the last one's gap has passed.
func (h *Hero) updateGlitch(t float64) {
	gl := h.spec.Glitch
	if !h.glitch.armed {
		h.glitch.armed = true
		h.glitch.next = t + gl.GapMin + gl.GapSpread*h.random()
		return
	}
	if t <= h.glitch.next {
		return
	}
	top := h.randInt(h.rows)
	shift := gl.ShiftMin + h.randInt(gl.ShiftSpread)
	if h.random() < half {
		shift = -shift
	}
	h.glitch = glitch{
		top: top, bottom: top + gl.RowsMin + h.randInt(gl.RowsSpread), shift: shift,
		until: t + gl.LengthMin + gl.LengthSpread*h.random(),
		next:  t + gl.GapMin + gl.GapSpread*h.random(),
		armed: true,
	}
}

// half is an even chance.
const half = 0.5

// Glitching reports whether the last frame showed a glitch band.
func (h *Hero) Glitching(t float64) bool { return h.glitch.armed && t < h.glitch.until }

// Plain is the last frame's glyphs, one string per row, without color.
func (h *Hero) Plain() []string { return h.PlainFrom(1) }

// PlainFrom is Plain showing only cells at level minLevel or brighter:
// what stands out of the field, for review without color.
func (h *Hero) PlainFrom(minLevel int) []string {
	out := make([]string, h.rows)
	for r := range h.rows {
		h.buf = h.buf[:0]
		for c := range h.cols {
			i := r*h.cols + c
			g := h.shown[i]
			if int(h.shade[i]) < minLevel {
				g = 0
			}
			h.buf = append(h.buf, h.spec.Glyphs[g])
		}
		out[r] = string(h.buf)
	}
	return out
}

// Lines is the last frame painted in pal's shades, one string per row.
// Runs of cells at the same level share one escape sequence. The slice
// is reused by the next call.
func (h *Hero) Lines(pal *Palette) []string {
	for r := range h.rows {
		h.buf = h.buf[:0]
		cur := uint8(0)
		for c := range h.cols {
			i := r*h.cols + c
			lv := h.shade[i]
			if lv != cur {
				if cur != 0 {
					h.buf = append(h.buf, pal.reset...)
				}
				if lv != 0 {
					h.buf = append(h.buf, pal.open[lv]...)
				}
				cur = lv
			}
			h.buf = append(h.buf, h.spec.Glyphs[h.shown[i]])
		}
		if cur != 0 {
			h.buf = append(h.buf, pal.reset...)
		}
		h.lines[r] = string(h.buf)
	}
	return h.lines
}
