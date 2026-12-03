package wordmark

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// cellKind is what a cell shows in a frame.
type cellKind uint8

const (
	cellBlank cellKind = iota
	cellField
	cellWord
	cellPacket
)

// Art is a laid-out wordmark ready to render frames. Frames are a pure
// function of the frame number: no state advances between calls, so
// rendering is safe from any goroutine and reproducible in tests.
type Art struct {
	spec   Spec
	lit    [][]bool // padded mask
	w, h   int
	dense  []rune
	light  []rune
	styles [cellPacket + 1]lipgloss.Style
	blank  string
}

// New lays out spec.Text at the largest scale that fits maxWidth and
// binds it to the kit's theme and glyphs.
func New(spec Spec, k *kit.Kit, maxWidth int) (*Art, error) {
	scale, err := spec.fitScale(maxWidth)
	if err != nil {
		return nil, err
	}
	mask, err := spec.scaled(scale)
	if err != nil {
		return nil, err
	}
	px, py := spec.Padding.X, spec.Padding.Y
	w, h := len(mask[0])+2*px, len(mask)+2*py
	lit := make([][]bool, h)
	for y := range lit {
		lit[y] = make([]bool, w)
		if my := y - py; my >= 0 && my < len(mask) {
			copy(lit[y][px:], mask[my])
		}
	}
	th := k.Theme()
	base := lipgloss.NewStyle()
	a := &Art{
		spec: spec, lit: lit, w: w, h: h,
		dense: []rune(k.Glyphs().RampDense),
		light: []rune(k.Glyphs().RampLight),
		blank: " ",
	}
	a.styles[cellField] = base.Foreground(th.Color(theme.Faint))
	a.styles[cellWord] = base.Foreground(th.Color(theme.StreamWord)).Bold(true)
	a.styles[cellPacket] = base.Foreground(th.Color(theme.StreamPacket))
	return a, nil
}

// Width is the art's width in cells.
func (a *Art) Width() int { return a.w }

// Height is the art's height in rows.
func (a *Art) Height() int { return a.h }

// Fits reports whether the art fits in width cells.
func (a *Art) Fits(width int) bool { return a.w <= width }

// Settled reports whether the reveal animation has finished at frame n.
func (a *Art) Settled(n int) bool { return n >= a.spec.RevealFrames }

// Frame renders frame n. Runs of cells with the same style are rendered
// together, so a frame costs a few dozen style applications, not one per
// cell.
func (a *Art) Frame(n int) string {
	var b strings.Builder
	b.Grow(a.w * a.h * 2)
	run := make([]rune, 0, a.w)
	for y := range a.h {
		if y > 0 {
			b.WriteByte('\n')
		}
		kind := cellBlank
		run = run[:0]
		for x := range a.w {
			k, r := a.cell(x, y, n)
			if k != kind && len(run) > 0 {
				a.flush(&b, kind, run)
				run = run[:0]
			}
			kind = k
			run = append(run, r)
		}
		a.flush(&b, kind, run)
	}
	return b.String()
}

func (a *Art) flush(b *strings.Builder, kind cellKind, run []rune) {
	if kind == cellBlank {
		b.WriteString(string(run))
		return
	}
	b.WriteString(a.styles[kind].Render(string(run)))
}

// Salts keep the hash streams for different decisions independent.
const (
	saltField uint64 = iota + 1
	saltPhase
	saltPeriod
	saltReveal
	saltPacketRow
	saltPacketOffset
	saltGlyph
)

func (a *Art) cell(x, y, n int) (cellKind, rune) {
	s := a.spec
	if a.lit[y][x] && a.revealed(x, y, n) {
		return cellWord, a.pick(a.dense, x, y, n, s.WordPeriod)
	}
	if a.onPacket(x, y, n) {
		return cellPacket, a.pick(a.light, x, y, n, s.CellPeriod)
	}
	if unit(hash(s.Seed, saltField, x, y)) < a.density(y) || a.lit[y][x] {
		return cellField, a.pick(a.light, x, y, n, s.CellPeriod)
	}
	return cellBlank, ' '
}

// density is the field density for row y: thinner inside the word band.
func (a *Art) density(y int) float64 {
	py := a.spec.Padding.Y
	if y >= py && y < a.h-py {
		return a.spec.HaloDensity
	}
	return a.spec.FieldDensity
}

// pick chooses a glyph that changes every period frames, each cell with
// its own phase and period, so the field shimmers instead of flashing.
func (a *Art) pick(ramp []rune, x, y, n int, p Span) rune {
	seed := a.spec.Seed
	period := p.Min + pickIndex(hash(seed, saltPeriod, x, y), p.Max-p.Min+1)
	phase := pickIndex(hash(seed, saltPhase, x, y), period)
	tick := (n + phase) / period
	return ramp[pickIndex(hash(seed, saltGlyph, x, y^tick<<shiftTick), len(ramp))]
}

// shiftTick moves the tick out of the row bits before mixing.
const shiftTick = 16

func (a *Art) revealed(x, y, n int) bool {
	if a.Settled(n) {
		return true
	}
	return unit(hash(a.spec.Seed, saltReveal, x, y)) < float64(n)/float64(a.spec.RevealFrames)
}

func (a *Art) onPacket(x, y, n int) bool {
	s := a.spec
	track := a.w + s.PacketLength
	for p := range s.Packets {
		if pickIndex(hash(s.Seed, saltPacketRow, p, 0), a.h) != y {
			continue
		}
		head := (n*s.PacketSpeed + pickIndex(hash(s.Seed, saltPacketOffset, p, 0), track)) % track
		if x <= head && x > head-s.PacketLength {
			return true
		}
	}
	return false
}
