package wordmark

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func mustSpec(t testing.TB) Spec {
	t.Helper()
	s, err := Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func seeded() Rand { return rand.New(rand.NewPCG(207, 1013)) }

func heroAt(t testing.TB, cols, rows int) *Hero {
	t.Helper()
	h := New(mustSpec(t), seeded())
	h.Resize(cols, rows)
	return h
}

func frameAt(t testing.TB, cols, rows int, at float64) string {
	t.Helper()
	h := heroAt(t, cols, rows)
	h.Step(at)
	if err := h.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(h.Plain(), "\n") + "\n"
}

var sizes = []struct{ cols, rows int }{{80, 12}, {160, 14}}

// TestFramesGolden pins the timeline: the first word's dim preview, its
// sweep with the scramble edge, the word held, the second word sweeping
// over the first, and the still frame shown when motion is off.
func TestFramesGolden(t *testing.T) {
	moments := []struct {
		name string
		at   float64
	}{
		{"preview", 0.1},
		{"sweep", 0.9},
		{"held", 2.0},
		{"second", 4.8},
	}
	for _, sz := range sizes {
		for _, m := range moments {
			name := fmt.Sprintf("frame_%dx%d_%s", sz.cols, sz.rows, m.name)
			t.Run(name, func(t *testing.T) { golden.Assert(t, name, frameAt(t, sz.cols, sz.rows, m.at)) })
		}
		name := fmt.Sprintf("frame_%dx%d_still", sz.cols, sz.rows)
		t.Run(name, func(t *testing.T) { golden.Assert(t, name, frameAt(t, sz.cols, sz.rows, mustSpec(t).StillTime)) })
	}
}

// TestGlitchGolden steps at the site's frame rate until a glitch band
// shows, and pins that frame.
func TestGlitchGolden(t *testing.T) {
	for _, sz := range sizes {
		h := heroAt(t, sz.cols, sz.rows)
		fps := h.spec.FPS
		found := false
		for n := range int(fps * 10) {
			at := float64(n) / fps
			h.Step(at)
			if h.Glitching(at) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%dx%d: no glitch in 10 s", sz.cols, sz.rows)
		}
		golden.Assert(t, fmt.Sprintf("frame_%dx%d_glitch", sz.cols, sz.rows), strings.Join(h.Plain(), "\n")+"\n")
	}
}

// TestMaskGolden: the word rasterized from Geist ExtraBold is legible.
func TestMaskGolden(t *testing.T) {
	r, err := mustSpec(t).Rasterize("wandersim", 120, 12)
	if err != nil {
		t.Fatal(err)
	}
	golden.Assert(t, "mask_wandersim_120x12", r.String('#', '.')+"\n")
	on := 0
	for _, in := range r.In {
		if in {
			on++
		}
	}
	if on < len(r.In)/20 {
		t.Fatalf("mask too sparse: %d of %d cells", on, len(r.In))
	}
}

func TestFrameShape(t *testing.T) {
	for _, sz := range sizes {
		h := heroAt(t, sz.cols, sz.rows)
		h.Step(2)
		lines := h.Plain()
		if len(lines) != sz.rows {
			t.Fatalf("rows = %d, want %d", len(lines), sz.rows)
		}
		for _, l := range lines {
			if len(l) != sz.cols {
				t.Fatalf("width = %d, want %d", len(l), sz.cols)
			}
		}
	}
}

func TestHeldWordIsDense(t *testing.T) {
	h := heroAt(t, 80, 12)
	h.Step(2)
	m := h.mask(h.spec.Words[0])
	for i, g := range m {
		if g == 0 {
			continue
		}
		if !strings.ContainsRune(h.spec.Dense, rune(h.spec.Glyphs[h.shown[i]])) {
			t.Fatalf("word cell %d shows %q, want a dense glyph", i, h.spec.Glyphs[h.shown[i]])
		}
	}
}

func TestDeterministic(t *testing.T) {
	if a, b := frameAt(t, 80, 12, 0.9), frameAt(t, 80, 12, 0.9); a != b {
		t.Fatal("same seed and moment gave different frames")
	}
}

func TestLinesPaintPlain(t *testing.T) {
	themes, err := theme.Load(assets.FS(), theme.Dir, "mono")
	if err != nil {
		t.Fatal(err)
	}
	h := heroAt(t, 80, 12)
	h.Step(2)
	pal := NewPalette(h.spec, themes[0])
	lines := h.Lines(pal)
	plain := h.Plain()
	for i, l := range lines {
		if got := ansi.Strip(l); got != plain[i] {
			t.Fatalf("row %d: stripped %q, want %q", i, got, plain[i])
		}
	}
	// Runs share escapes: far fewer sequences than lit cells.
	opens, lit := 0, 0
	for i, l := range lines {
		opens += strings.Count(l, "\x1b[") / 2
		lit += len(strings.ReplaceAll(plain[i], " ", ""))
	}
	if opens == 0 || opens >= lit {
		t.Fatalf("%d runs for %d lit cells", opens, lit)
	}
}

func TestPaletteShades(t *testing.T) {
	themes, err := theme.Load(assets.FS(), theme.Dir, "mono")
	if err != nil {
		t.Fatal(err)
	}
	s := mustSpec(t)
	p := NewPalette(s, themes[0])
	fg := themes[0].Color(theme.Foreground)
	top := string(p.open[s.Levels])
	want := fmt.Sprintf("38;2;%d;%d;%d", fg.R, fg.G, fg.B)
	if !strings.Contains(top, want) || !strings.Contains(top, "1") {
		t.Fatalf("top level %q, want the foreground %s, bold", top, want)
	}
	if strings.Contains(string(p.open[s.BoldLevel-1]), "[1;") {
		t.Fatalf("level under bold is bold: %q", p.open[s.BoldLevel-1])
	}
}

func TestResizeRebuildsMasks(t *testing.T) {
	h := heroAt(t, 80, 12)
	h.Step(2)
	h.Resize(120, 12)
	h.Step(2)
	if c, r := h.Size(); c != 120 || r != 12 || len(h.Plain()[0]) != 120 {
		t.Fatalf("size %dx%d after resize", c, r)
	}
	if len(h.mask(h.spec.Words[0])) != 120*12 {
		t.Fatal("mask not rebuilt for the new size")
	}
}

func TestEmptyGrid(t *testing.T) {
	h := New(mustSpec(t), seeded())
	h.Step(1)
	if len(h.Plain()) != 0 {
		t.Fatal("a zero grid drew rows")
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]string{
		"no words":  `{"words": [], "glyphs": " ab", "dense": "a"}`,
		"glyphs":    `{"words": ["x"], "glyphs": "ab", "dense": "a"}`,
		"dense":     `{"words": ["x"], "glyphs": " ab", "dense": "z"}`,
		"numbers":   `{"words": ["x"], "glyphs": " ab", "dense": "a"}`,
		"bad field": `{"nope": 1}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(fstest.MapFS{File: {Data: []byte(body)}})
			if err == nil {
				t.Fatal("loaded a bad spec")
			}
		})
	}
	_, err := Load(fstest.MapFS{})
	if err == nil || errors.Is(err, ErrNoWords) {
		t.Fatalf("missing file: %v", err)
	}
}

// BenchmarkFrame is one hero frame on a 200×12 terminal: step the field,
// the words and the glitch, then paint the rows.
func BenchmarkFrame(b *testing.B) {
	themes, err := theme.Load(assets.FS(), theme.Dir, "mono")
	if err != nil {
		b.Fatal(err)
	}
	h := heroAt(b, 200, 12)
	pal := NewPalette(h.spec, themes[0])
	h.Step(0)
	b.ReportAllocs()
	at := 0.0
	for b.Loop() {
		at += 1 / h.spec.FPS
		h.Step(at)
		_ = h.Lines(pal)
	}
}
