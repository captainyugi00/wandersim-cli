package kit

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// workingText is test copy in the shape of text.json's "working".
var workingText = WorkingText{
	Detail: "(%s)", In: "%s %s in", Cached: "(%s cached)", Out: "%s %s out", Thinking: "%s %s thinking",
}

var workingMotion = WorkingMotion{Glyph: 120 * time.Millisecond, Shimmer: 90 * time.Millisecond, Band: 3, Animate: true}

func TestGlyphStepPingPong(t *testing.T) {
	got := make([]int, 0, 12)
	for i := range 12 {
		got = append(got, GlyphStep(time.Duration(i)*120*time.Millisecond, 120*time.Millisecond, 6))
	}
	want := []int{0, 1, 2, 3, 4, 5, 4, 3, 2, 1, 0, 1}
	if !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	// Within one interval the glyph holds, however many frames pass.
	for f := range 7 {
		if s := GlyphStep(time.Duration(f)*17*time.Millisecond, 120*time.Millisecond, 6); s != 0 {
			t.Fatalf("frame %d moved to %d before the interval", f, s)
		}
	}
	if GlyphStep(time.Second, 0, 4) != 3 || GlyphStep(time.Second, time.Second, 1) != 0 {
		t.Fatal("degenerate spinners should stand on their last glyph")
	}
}

func TestWorkingLineGolden(t *testing.T) {
	full := Working{
		Verb: "Wandering", Elapsed: 12 * time.Second, In: 18_400, Cached: 12_100, Out: 1_234, Thinking: 340,
		State: "thinking with medium effort",
	}
	still := workingMotion
	still.Animate = false
	cases := []struct {
		name  string
		ascii bool
		w     Working
		m     WorkingMotion
		width int
	}{
		{name: "full", w: full, m: workingMotion, width: 120},
		{name: "no_cache", w: full, m: workingMotion, width: 96},
		{name: "narrow", w: full, m: workingMotion, width: 80},
		{name: "narrower", w: full, m: workingMotion, width: 56},
		{name: "start", w: Working{Verb: "Drifting", Elapsed: 2 * time.Second, Out: 67, State: "writing"}, m: still, width: 120},
		{name: "ascii", ascii: true, w: full, m: still, width: 120},
	}
	out := make([]string, 0, len(cases))
	for _, c := range cases {
		k := newKit(t, "mono", !c.ascii)
		out = append(out, c.name+": "+plain(k.WorkingLine(c.w, c.m, workingText, c.width)))
	}
	golden.Assert(t, "kit_working", strings.Join(out, "\n"))
}

// The line is written with the theme's own styles: unshimmered it is
// exactly the primary tone.
func TestWorkingLineStyles(t *testing.T) {
	k := newKit(t, "ember", true)
	still := workingMotion
	still.Animate = false
	w := Working{Verb: "Mapping", Out: 5}
	got := k.WorkingLine(w, still, workingText, 80)
	if want := k.Paint(TonePrimary, plain(got)); got != want {
		t.Fatalf("line %q, want %q", got, want)
	}
	// Mid-sweep the band is drawn in the strong tone.
	w.Elapsed = 4 * workingMotion.Shimmer
	shim := k.WorkingLine(w, workingMotion, workingText, 80)
	if !strings.Contains(shim, k.sgr.strongOn+"app") {
		t.Fatalf("no bright band over the verb: %q", shim)
	}
}

func BenchmarkWorkingLine(b *testing.B) {
	k := newKit(b, "mono", true)
	w := Working{Verb: "Wandering", Elapsed: 12 * time.Second, In: 18_400, Cached: 12_100, Out: 1_234, Thinking: 340, State: "writing"}
	b.ReportAllocs()
	for b.Loop() {
		w.Elapsed += 33 * time.Millisecond
		_ = k.WorkingLine(w, workingMotion, workingText, 160)
	}
}
