package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
)

// heroEntry is the site's animated wordmark at the top of an empty
// session: the glyph field with the word sweeping in. Frames are
// computed in Update, on ticks and resizes; Lines only returns the last
// one. Once the first prompt is sent it freezes on the frame it shows
// and scrolls away with the transcript like any other entry.
type heroEntry struct {
	hero *wordmark.Hero
	pal  *wordmark.Palette
	// palKit is the kit pal was built for; a theme change rebuilds it.
	palKit  *kit.Kit
	start   time.Time
	at      float64
	frozen  bool
	lines   []string
	version uint64
}

// Lines implements Entry.
func (e *heroEntry) Lines(*kit.Kit, int) []string { return e.lines }

// Version implements Entry.
func (e *heroEntry) Version() uint64 { return e.version }

// animating reports whether the hero needs ticks: it moves while shown
// and not frozen.
func (e *heroEntry) animating() bool {
	_, rows := e.hero.Size()
	return !e.frozen && rows > 0
}

// render computes and paints the frame at seconds since the start.
func (e *heroEntry) render(at float64) {
	e.at = at
	e.hero.Step(at)
	e.lines = e.hero.Lines(e.pal)
	e.version++
}

// newHero starts the wordmark for a fresh session: animated from now,
// or the site's still frame when motion is off.
func (m *Model) newHero() *heroEntry {
	if m.opts.Hero == nil {
		return nil
	}
	h := m.opts.Hero()
	e := &heroEntry{hero: h, start: m.opts.now()}
	if !m.opts.UI.Animations {
		e.at, e.frozen = h.Spec().StillTime, true
	}
	return e
}

// heroRows is the hero's height: ui.hero.rows, less on a short terminal
// so ui.hero.keep_rows of transcript remain, and none under
// ui.hero.min_rows.
func (m *Model) heroRows() int {
	cfg := m.opts.UI.Hero
	rows := min(cfg.Rows, m.transcriptHeight()-cfg.KeepRows)
	if rows < cfg.MinRows {
		return 0
	}
	return rows
}

// layoutHero fits the hero to the screen and the theme. It runs after
// every update, so View only reads its lines, and starts the ticks when
// a hidden hero comes into view.
func (m *Model) layoutHero() tea.Cmd {
	e := m.hero
	if e == nil || m.width <= 0 {
		return nil
	}
	cols, rows := m.bodyWidth(), m.heroRows()
	c, r := e.hero.Size()
	if c == cols && r == rows && e.palKit == m.opts.Kit {
		return nil
	}
	if e.palKit != m.opts.Kit {
		e.pal, e.palKit = wordmark.NewPalette(e.hero.Spec(), m.opts.Kit.Theme()), m.opts.Kit
	}
	e.hero.Resize(cols, rows)
	e.render(e.at)
	if e.animating() {
		return m.startTicks()
	}
	return nil
}

// tickHero advances the hero to now and reports whether it still moves.
func (m *Model) tickHero(now time.Time) bool {
	e := m.hero
	if e == nil || !e.animating() {
		return false
	}
	e.render(now.Sub(e.start).Seconds())
	return true
}

// freezeHero stops the hero on the frame it shows: the session has
// started.
func (m *Model) freezeHero() {
	if m.hero != nil {
		m.hero.frozen = true
	}
}
