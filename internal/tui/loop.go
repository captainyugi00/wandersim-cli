package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// loop is a running /loop: the prompt, its pacing, and when it runs
// next.
type loop struct {
	commands.Loop
	runs    int
	started time.Time
	// next is when the next run starts; zero while one runs.
	next time.Time
	// gen tells a stale wake-up from the current one.
	gen int
}

// loopMsg wakes a loop for its next run.
type loopMsg struct{ gen int }

// startLoop replaces any loop with l and runs it at once.
func (m *Model) startLoop(l commands.Loop) tea.Cmd {
	if m.turn != nil {
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.Busy, Tone: kit.ToneMuted})
		return nil
	}
	m.loopGen++
	m.loop = &loop{Loop: l, gen: m.loopGen}
	return m.runLoop()
}

// runLoop starts the loop's next run.
func (m *Model) runLoop() tea.Cmd {
	lp := m.loop
	lp.runs++
	lp.started, lp.next = m.opts.now(), time.Time{}
	m.transcript.Append(&UserEntry{Text: lp.Prompt})
	return m.startTurn(lp.Prompt)
}

// afterLoopRun schedules the next run once a run ends, or ends the loop.
func (m *Model) afterLoopRun(state turnState) tea.Cmd {
	lp := m.loop
	if lp == nil {
		return nil
	}
	switch {
	case state != stateDone:
		m.stopLoop(m.opts.Text.LoopHalted)
		return nil
	case lp.runs >= lp.MaxRuns:
		m.stopLoop(m.opts.Text.LoopFinished)
		return nil
	}
	now := m.opts.now()
	lp.next = now.Add(lp.Gap)
	if lp.Every > 0 {
		lp.next = later(lp.started.Add(lp.Every), now)
	}
	return m.opts.after(lp.next.Sub(now), loopMsg{gen: lp.gen})
}

func (m *Model) onLoop(msg loopMsg) tea.Cmd {
	if m.loop == nil || msg.gen != m.loop.gen || m.turn != nil {
		return nil
	}
	return m.runLoop()
}

// stopLoop ends the loop with a notice of how many runs it made.
func (m *Model) stopLoop(format string) {
	if m.loop == nil {
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.LoopNone, Tone: kit.ToneMuted})
		return
	}
	m.transcript.Append(&NoticeEntry{Text: fmt.Sprintf(format, m.loop.runs), Tone: kit.ToneMuted})
	m.loop = nil
}

// loopLine is the line above the prompt while a loop runs: its run
// count, and when it runs next.
func (m *Model) loopLine() string {
	lp := m.loop
	if lp == nil {
		return ""
	}
	k := m.opts.Kit
	text := fmt.Sprintf(m.opts.Text.StatusLoopRunning, lp.runs, lp.MaxRuns)
	if !lp.next.IsZero() {
		text = fmt.Sprintf(m.opts.Text.StatusLoop, lp.runs, lp.MaxRuns, lp.next.Format(m.opts.Text.LoopTimeFormat))
	}
	return k.Truncate(k.Paint(kit.TonePrimary, k.Glyphs().Section)+" "+k.Paint(kit.ToneMuted, text), m.width)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
