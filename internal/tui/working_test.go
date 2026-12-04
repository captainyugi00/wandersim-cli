package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// workModel is a test shell whose turns animate on the still test
// clock, which tests move by hand.
func workModel(t *testing.T, animate bool) (*Model, *time.Time) {
	t.Helper()
	m := testModel(t, nil)
	m.opts.UI.Animations = animate
	now := testClock
	m.opts.Now = func() time.Time { return now }
	return m, &now
}

// lastLine is the entry's last line, plain.
func lastLine(k *kit.Kit, e *LiveEntry, width int) string {
	lines := e.Lines(k, width)
	return ansi.Strip(lines[len(lines)-1])
}

// runes is n characters of streamed text.
func runes(n int) string { return strings.Repeat("x", n) }

func asciiKit(t *testing.T) *kit.Kit {
	t.Helper()
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return kit.New(testKit(t).Theme(), sets.Pick(false))
}

// TestWorkingLineGolden renders the working line in each state, on an
// injected clock and verb.
func TestWorkingLineGolden(t *testing.T) {
	shell := domain.ToolCall{ID: "s1", Name: "shell", Args: json.RawMessage(`{"command":"go test ./..."}`)}
	usage := domain.Usage{InputTokens: 18_400, CachedInputTokens: 12_100, OutputTokens: 1_234, ThinkingTokens: 340}
	cases := []struct {
		name    string
		animate bool
		ascii   bool
		width   int
		at      time.Duration
		chunks  []domain.Chunk
	}{
		{name: "thinking_2s", animate: true, at: 2 * time.Second, chunks: []domain.Chunk{domain.ThinkingDelta{Text: runes(40)}}},
		{name: "writing_14s", animate: true, at: 14 * time.Second, chunks: []domain.Chunk{
			domain.ThinkingDelta{Text: runes(400)}, domain.TextDelta{Text: runes(4_800)},
		}},
		{name: "running_shell", animate: true, at: 5 * time.Second, chunks: []domain.Chunk{domain.ToolCallChunk{Call: shell}}},
		{name: "running_three", animate: true, at: 5 * time.Second, chunks: []domain.Chunk{
			domain.ToolCallChunk{Call: shell},
			domain.ToolCallChunk{Call: domain.ToolCall{ID: "r1", Name: "read_file"}},
			domain.ToolCallChunk{Call: domain.ToolCall{ID: "r2", Name: "read_file"}},
		}},
		{name: "retrying", animate: true, at: 3 * time.Second, chunks: []domain.Chunk{
			domain.TextDelta{Text: runes(80)}, domain.Reconnecting{Attempt: 2, Max: 6, Delay: 4 * time.Second},
		}},
		{name: "upstream_retrying", animate: true, at: 3 * time.Second, chunks: []domain.Chunk{
			domain.TextDelta{Text: runes(80)}, domain.Reconnecting{Attempt: 4, Delay: 12 * time.Second, Upstream: true},
		}},
		{name: "full_breakdown", animate: true, at: 72 * time.Second, chunks: []domain.Chunk{
			domain.ThinkingDelta{Text: runes(80)}, domain.UsageChunk{Usage: usage}, domain.TextDelta{Text: runes(40)},
		}},
		{name: "narrow", animate: true, width: 64, at: 72 * time.Second, chunks: []domain.Chunk{
			domain.ThinkingDelta{Text: runes(80)}, domain.UsageChunk{Usage: usage}, domain.TextDelta{Text: runes(40)},
		}},
		{name: "animations_off", at: 14 * time.Second, chunks: []domain.Chunk{domain.TextDelta{Text: runes(4_400)}}},
		{name: "ascii", ascii: true, at: 72 * time.Second, chunks: []domain.Chunk{
			domain.ThinkingDelta{Text: runes(80)}, domain.UsageChunk{Usage: usage}, domain.TextDelta{Text: runes(40)},
		}},
	}
	out := make([]string, 0, len(cases))
	for _, c := range cases {
		m, now := workModel(t, c.animate)
		e := m.newEntry()
		for _, ch := range c.chunks {
			e.apply(ch, *now)
		}
		// Tick every frame up to the time shown, as the shell would.
		frame := time.Second / time.Duration(m.opts.UI.FPS)
		if c.animate {
			for at := frame; at < c.at; at += frame {
				*now = testClock.Add(at)
				e.tick(*now, m.opts.UI.RiseDuration.Std())
			}
			*now = testClock.Add(c.at)
			e.tick(*now, m.opts.UI.RiseDuration.Std())
		} else {
			// Without ticks the line moves with the chunks.
			*now = testClock.Add(c.at)
			e.apply(domain.Resumed{}, *now)
		}
		k := testKit(t)
		if c.ascii {
			k = asciiKit(t)
		}
		width := c.width
		if width == 0 {
			width = 120
		}
		out = append(out, c.name+":\n"+lastLine(k, e, width))
	}
	golden.Assert(t, "working_line", strings.Join(out, "\n")+"\n")
}

// The spinner follows wall time: shells ticking at different rates show
// the same glyph at the same moment.
func TestWorkingGlyphIgnoresFPS(t *testing.T) {
	k := testKit(t)
	glyphAt := func(fps int, samples []time.Duration) []string {
		m, now := workModel(t, true)
		e := m.newEntry()
		frame := time.Second / time.Duration(fps)
		got := make([]string, 0, len(samples))
		at := time.Duration(0)
		for _, s := range samples {
			for ; at+frame <= s; at += frame {
				*now = testClock.Add(at + frame)
				e.tick(*now, m.opts.UI.RiseDuration.Std())
			}
			*now = testClock.Add(s)
			e.tick(*now, m.opts.UI.RiseDuration.Std())
			got = append(got, strings.Fields(lastLine(k, e, 120))[0])
		}
		return got
	}
	samples := make([]time.Duration, 0, 24)
	for i := range 24 {
		samples = append(samples, time.Duration(i)*130*time.Millisecond)
	}
	slow, fast := glyphAt(12, samples), glyphAt(60, samples)
	if strings.Join(slow, "") != strings.Join(fast, "") {
		t.Fatalf("glyphs differ by frame rate:\n12fps %v\n60fps %v", slow, fast)
	}
	if strings.Join(slow, "") == strings.Repeat(slow[0], len(slow)) {
		t.Fatalf("the spinner never moved: %v", slow)
	}
}

// Live estimates count up, and the provider's usage settles them to the
// exact numbers over a few frames.
func TestWorkingTokensReachExactUsage(t *testing.T) {
	m, now := workModel(t, true)
	e := m.newEntry()
	tick := func(n int) {
		for range n {
			*now = now.Add(time.Second / time.Duration(m.opts.UI.FPS))
			e.tick(*now, m.opts.UI.RiseDuration.Std())
		}
	}
	e.apply(domain.ThinkingDelta{Text: runes(400)}, *now)
	e.apply(domain.TextDelta{Text: runes(4_000)}, *now)
	if e.work.shown.OutputTokens != 0 {
		t.Fatal("counts move on ticks, not at once")
	}
	tick(1)
	if got := e.work.shown.OutputTokens; got <= 0 || got >= 1_000 {
		t.Fatalf("after one frame the count is on its way up, got %d", got)
	}
	tick(4 * m.opts.UI.Working.CountFrames)
	if got := e.work.shown; got.OutputTokens != 1_000 || got.ThinkingTokens != 100 {
		t.Fatalf("estimate: %+v", got)
	}
	exact := domain.Usage{InputTokens: 9_000, CachedInputTokens: 4_000, OutputTokens: 1_077, ThinkingTokens: 93}
	e.apply(domain.UsageChunk{Usage: exact}, *now)
	tick(1)
	if e.work.shown == exact {
		t.Fatal("the exact count is eased in, not jumped to")
	}
	tick(4 * m.opts.UI.Working.CountFrames)
	if e.work.shown != exact {
		t.Fatalf("shown %+v, want the exact usage %+v", e.work.shown, exact)
	}
	// A second model call adds to the first.
	e.apply(domain.TextDelta{Text: runes(8)}, *now)
	e.apply(domain.UsageChunk{Usage: domain.Usage{InputTokens: 10_000, OutputTokens: 3}}, *now)
	tick(4 * m.opts.UI.Working.CountFrames)
	if e.work.shown.InputTokens != 19_000 || e.work.shown.OutputTokens != 1_080 {
		t.Fatalf("second call: %+v", e.work.shown)
	}
}

// The working line shows from the turn's start to its end, in every
// state, and is gone once it ends.
func TestWorkingLineSpansTheTurn(t *testing.T) {
	m := testModel(t, fullTurn())
	typeText(m, "fix the bug")
	m.Update(keyMsg("enter"))
	verb := m.opts.Text.Working.Verbs[0]
	if !strings.Contains(screen(m), verb) {
		t.Fatalf("no working line before the first chunk:\n%s", screen(m))
	}
	for m.turn != nil {
		m.Update(m.turn.pull()())
		if m.turn != nil && !strings.Contains(screen(m), verb) {
			t.Fatalf("the working line left mid-turn:\n%s", screen(m))
		}
	}
	if strings.Contains(screen(m), verb) {
		t.Fatalf("the working line stays after the turn:\n%s", screen(m))
	}
}

// A tick that moves nothing the line shows does not redraw the entry.
func TestWorkingTickRedrawsOnlyOnChange(t *testing.T) {
	m, now := workModel(t, true)
	e := m.newEntry()
	e.tick(*now, m.opts.UI.RiseDuration.Std())
	v := e.Version()
	*now = now.Add(time.Millisecond)
	e.tick(*now, m.opts.UI.RiseDuration.Std())
	if e.Version() != v {
		t.Fatal("a tick within the same glyph, shimmer and second redrew the entry")
	}
	*now = now.Add(m.opts.UI.Working.GlyphInterval.Std())
	e.tick(*now, m.opts.UI.RiseDuration.Std())
	if e.Version() == v {
		t.Fatal("the next glyph did not redraw the entry")
	}
}
