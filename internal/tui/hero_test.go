package tui

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// heroClock is a settable clock.
type heroClock struct{ now time.Time }

func (c *heroClock) Now() time.Time { return c.now }

func heroModel(tb testing.TB, animate bool, width, height int) (*Model, *heroClock) {
	tb.Helper()
	text, err := LoadText(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	keys, err := LoadKeymap(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	spec, err := wordmark.Load(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	cfg := config.Defaults()
	ui := cfg.UI
	ui.Animations = animate
	clock := &heroClock{now: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}
	m := New(Options{
		Kit: testKit(tb), UI: ui, Keys: keys, Text: text, KeyEnv: cfg.API.KeyEnv, Links: cfg.Auth.Links,
		Now:  clock.Now,
		Hero: func() *wordmark.Hero { return wordmark.New(spec, rand.New(rand.NewPCG(207, 1013))) },
	})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m, clock
}

// TestHeroStillGolden: with motion off the welcome screen shows the
// site's still frame, and nothing ticks.
func TestHeroStillGolden(t *testing.T) {
	m, _ := heroModel(t, false, 80, 30)
	if m.Init(); m.ticking {
		t.Fatal("a still hero ticks")
	}
	golden.Assert(t, "hero_still", screen(m))
}

// TestHeroAnimatesGolden: ticks advance the hero with the clock; the
// frame at 2 s holds the first word.
func TestHeroAnimatesGolden(t *testing.T) {
	m, clock := heroModel(t, true, 80, 30)
	m.Init()
	if !m.ticking {
		t.Fatal("the hero does not start the ticks")
	}
	clock.now = clock.now.Add(2 * time.Second)
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd == nil {
		t.Fatal("a moving hero stopped ticking")
	}
	golden.Assert(t, "hero_held", screen(m))
	assertFits(t, m, 80, 30)
}

// TestHeroStopsAfterFirstPrompt: sending the first prompt freezes the
// hero where it is and the ticks stop.
func TestHeroStopsAfterFirstPrompt(t *testing.T) {
	m, clock := heroModel(t, true, 80, 30)
	m.Init()
	clock.now = clock.now.Add(time.Second)
	m.onAnim(animTick{gen: m.animGen})
	typeText(m, "hello")
	press(m, "enter")
	frozen := m.hero.version
	clock.now = clock.now.Add(time.Second)
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd != nil || m.ticking {
		t.Fatal("ticks go on after the first prompt")
	}
	if m.hero.version != frozen {
		t.Fatal("the hero moved after the first prompt")
	}
	if !strings.Contains(screen(m), "hello") {
		t.Fatal("the prompt is not in the transcript")
	}
	// A resize redraws the frozen frame at its moment.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if c, _ := m.hero.hero.Size(); c != 100 || m.ticking {
		t.Fatalf("resize: width %d, ticking %v", c, m.ticking)
	}
}

// TestHeroGoesOnResume: a resumed session replaces the welcome screen,
// and the hero's ticks stop with it.
func TestHeroGoesOnResume(t *testing.T) {
	m, _ := heroModel(t, true, 80, 30)
	m.Init()
	m.replay(nil)
	if cmd := m.onAnim(animTick{gen: m.animGen}); cmd != nil || m.ticking || m.hero != nil {
		t.Fatal("the hero outlived the resumed session's replay")
	}
}

// TestHeroHeight: the hero takes ui.hero.rows, gives way on short
// terminals and hides below ui.hero.min_rows.
func TestHeroHeight(t *testing.T) {
	cfg := config.Defaults().UI.Hero
	for _, tc := range []struct {
		height int
		want   int
	}{
		{40, cfg.Rows},
		{10, 0},
	} {
		m, _ := heroModel(t, false, 80, tc.height)
		if _, rows := m.hero.hero.Size(); rows != tc.want {
			t.Fatalf("height %d: hero rows %d, want %d", tc.height, rows, tc.want)
		}
		if got := len(m.hero.lines); got != tc.want {
			t.Fatalf("height %d: %d hero lines, want %d", tc.height, got, tc.want)
		}
		assertFits(t, m, 80, tc.height)
	}
}

// TestHeaderCaretBlinks: the header's block caret follows the blink.
func TestHeaderCaretBlinks(t *testing.T) {
	m, _ := heroModel(t, true, 80, 30)
	g := m.opts.Kit.Glyphs().Caret
	if !strings.Contains(screen(m), m.opts.Text.Name+g) {
		t.Fatal("no caret after the header's wordmark")
	}
	m.Update(caretTick{gen: m.blink})
	if strings.Contains(strings.SplitN(screen(m), "\n", 2)[0], g) {
		t.Fatal("the header caret did not blink off")
	}
}

// BenchmarkHeroTick is one hero tick on a 200-column terminal: advance
// the frame and draw the screen.
func BenchmarkHeroTick(b *testing.B) {
	m, clock := heroModel(b, true, 200, 50)
	m.Init()
	b.ReportAllocs()
	for b.Loop() {
		clock.now = clock.now.Add(time.Second / 30)
		m.onAnim(animTick{gen: m.animGen})
		_ = m.render()
	}
}
