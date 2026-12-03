package wordmark

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func newArt(t testing.TB, width int, mutate func(*Spec)) (*Art, error) {
	t.Helper()
	spec, err := Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(&spec)
	}
	themes, err := theme.Load(assets.FS(), theme.Dir, "mono")
	if err != nil {
		t.Fatal(err)
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return New(spec, kit.New(themes[0], sets.Unicode), width)
}

// narrow is a classic 80-column terminal; wide fits the 2x scale.
const (
	narrow = 80
	wide   = 200
)

func mustArt(t testing.TB) *Art { return mustArtAt(t, narrow) }

func mustArtAt(t testing.TB, width int) *Art {
	t.Helper()
	a, err := newArt(t, width, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestFramesGolden(t *testing.T) {
	a := mustArt(t)
	golden.Assert(t, "frame_first", ansi.Strip(a.Frame(0)))
	golden.Assert(t, "frame_settled", ansi.Strip(a.Frame(a.spec.RevealFrames)))
}

func TestFrameShape(t *testing.T) {
	a := mustArt(t)
	lines := strings.Split(ansi.Strip(a.Frame(0)), "\n")
	if len(lines) != a.Height() {
		t.Fatalf("rows = %d, want %d", len(lines), a.Height())
	}
	for i, l := range lines {
		if w := kit.Width(l); w != a.Width() {
			t.Fatalf("row %d width %d, want %d", i, w, a.Width())
		}
	}
	if !a.Fits(a.Width()) || a.Fits(a.Width()-1) {
		t.Fatal("Fits boundary")
	}
}

func TestFramesAreDeterministicAndMove(t *testing.T) {
	a := mustArt(t)
	const n = 40
	first, again := a.Frame(n), mustArt(t).Frame(n)
	if first != again {
		t.Fatal("same frame number rendered differently by two arts")
	}
	if a.Frame(n) == a.Frame(n+1) {
		t.Fatal("consecutive frames identical: nothing animates")
	}
}

// Once settled, every lit pixel shows a dense glyph.
func TestSettledShowsWholeWord(t *testing.T) {
	a := mustArt(t)
	lines := strings.Split(ansi.Strip(a.Frame(a.spec.RevealFrames)), "\n")
	dense := string(a.dense)
	for y, row := range a.lit {
		cells := []rune(lines[y])
		for x, on := range row {
			if on && !strings.ContainsRune(dense, cells[x]) {
				t.Fatalf("lit pixel (%d,%d) shows %q", x, y, cells[x])
			}
		}
	}
	if !a.Settled(a.spec.RevealFrames) || a.Settled(0) {
		t.Fatal("Settled boundary")
	}
}

func TestReveal(t *testing.T) {
	a := mustArt(t)
	count := func(n int) int {
		c := 0
		for y, row := range a.lit {
			for x, on := range row {
				if on && a.revealed(x, y, n) {
					c++
				}
			}
		}
		return c
	}
	half, full := count(a.spec.RevealFrames/2), count(a.spec.RevealFrames)
	if count(0) != 0 || half == 0 || half >= full {
		t.Fatalf("reveal not progressive: 0→%d, half→%d, full→%d", count(0), half, full)
	}
}

func TestSpecErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Spec)
		want   error
	}{
		{"missing letter", func(s *Spec) { s.Text = "wz" }, ErrMissingLetter},
		{"ragged", func(s *Spec) {
			rows := append([]string(nil), s.Font["a"]...)
			rows[1] += "#"
			s.Font["a"] = rows
		}, ErrRaggedLetter},
		{"height", func(s *Spec) { s.Font["a"] = s.Font["a"][:1] }, ErrLetterHeight},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := newArt(t, narrow, tt.mutate); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	bad := Spec{CellPeriod: Span{Min: 0, Max: 1}, WordPeriod: Span{Min: 1, Max: 1}}
	if err := bad.validate(); !errors.Is(err, ErrBadSpan) {
		t.Fatalf("err = %v", err)
	}
}

func TestScaleFitsWidth(t *testing.T) {
	small, big := mustArtAt(t, narrow), mustArtAt(t, wide)
	if !small.Fits(narrow) || !big.Fits(wide) {
		t.Fatalf("art wider than terminal: %d/%d, %d/%d", small.Width(), narrow, big.Width(), wide)
	}
	if big.Height() != 2*small.Height()-2*small.spec.Padding.Y {
		t.Fatalf("2x height = %d, small = %d", big.Height(), small.Height())
	}
}

func BenchmarkFrame(b *testing.B) {
	a := mustArt(b)
	b.ReportAllocs()
	for i := range b.N {
		_ = a.Frame(i)
	}
}
