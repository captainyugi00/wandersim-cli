package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// navFor maps shell actions to view navigation.
var navFor = map[Action]commands.Nav{
	ActUp:        commands.NavUp,
	ActDown:      commands.NavDown,
	ActSubmit:    commands.NavSelect,
	ActInterrupt: commands.NavCancel,
	ActBackspace: commands.NavErase,
}

// pageFor maps shell actions to paging, for views that page.
var pageFor = map[Action]commands.Page{
	ActPageUp:   commands.PageUp,
	ActPageDown: commands.PageDown,
	ActHome:     commands.PageTop,
	ActEnd:      commands.PageBottom,
	ActTop:      commands.PageTop,
	ActBottom:   commands.PageBottom,
}

// viewKey sends a key to the open view. Every key belongs to the view
// while it is open, except quitting.
func (m *Model) viewKey(msg tea.KeyPressMsg, act Action, bound bool) (tea.Cmd, bool) {
	if bound && act == ActQuit {
		return nil, false
	}
	if a, ok := m.panel.(commands.Actor); ok {
		if va, bound := m.opts.Keys.ResolveView(msg.String()); bound && a.Act(va) {
			return m.preview(), true
		}
	}
	if nav, ok := navFor[act]; ok && bound {
		out, done := m.panel.Nav(m.opts.context(), nav)
		if done {
			return m.closeView(out, done), true
		}
		return m.preview(), true
	}
	if p, ok := m.panel.(commands.Pager); ok && bound {
		if pg, ok := pageFor[act]; ok {
			p.Page(pg)
			return m.preview(), true
		}
	}
	if !bound && msg.Text != "" {
		m.panel.Type(msg.Text)
		return m.preview(), true
	}
	return nil, true
}

// preview applies a live view's preview of the option under its cursor.
func (m *Model) preview() tea.Cmd {
	if p, ok := m.panel.(commands.Previewer); ok {
		return m.apply(p.Preview())
	}
	return nil
}

// closeView applies a view's final outcome.
func (m *Model) closeView(out commands.Outcome, done bool) tea.Cmd {
	if !done {
		return nil
	}
	if c, ok := m.panel.(commands.Closer); ok {
		c.Close()
	}
	m.panel, m.waking = nil, false
	if out == nil {
		return nil
	}
	return m.apply(out)
}

// minTranscriptRows is the transcript a sized view always leaves.
const minTranscriptRows = 1

// fitPanel tells a sized view the room it has: everything but the
// chrome, the prompt and a line of transcript.
func (m *Model) fitPanel() {
	if s, ok := m.panel.(commands.Sizer); ok && m.width > 0 {
		s.Resize(m.width, max(0, m.height-chromeRows-len(m.promptLines())-m.belowRows()-m.gap()-minTranscriptRows))
	}
}

// tickPanel advances a live view and reports whether it still needs
// ticks: always for plain live views, while animating for Animators.
func (m *Model) tickPanel(now time.Time) bool {
	t, ok := m.panel.(commands.Ticker)
	if !ok {
		return false
	}
	t.Tick(now)
	if a, ok := m.panel.(commands.Animator); ok {
		return a.Animating()
	}
	return true
}

// wakeMsg reports that a still view has news.
type wakeMsg struct {
	view commands.View
	more bool
}

// waitPanel waits, off the update loop, for news from a still view, so
// the shell can stop ticking without missing what comes next.
func (m *Model) waitPanel() tea.Cmd {
	w, ok := m.panel.(commands.Waker)
	if !ok || m.waking {
		return nil
	}
	m.waking = true
	view, ctx := m.panel, m.opts.context()
	return func() tea.Msg { return wakeMsg{view: view, more: w.Wait(ctx)} }
}

// onWake restarts the ticks when the open view has news.
func (m *Model) onWake(msg wakeMsg) tea.Cmd {
	if msg.view != m.panel {
		return nil
	}
	m.waking = false
	if msg.more {
		return m.startTicks()
	}
	return nil
}

// viewLines renders the open view above the prompt.
func (m *Model) viewLines() []string {
	if m.panel == nil {
		return nil
	}
	return m.panel.Lines(m.opts.Kit, m.width)
}

// footerLine is a screen row counted from the first line above the
// prompt, where an open view or the palette starts.
func (m *Model) footerLine(row int) int {
	return row - (transcriptTop + m.transcriptHeight() + m.worldRows() + m.gap() + 1)
}

// viewLine is the open view's line at a screen row, if the row is on
// the view.
func (m *Model) viewLine(row int) (int, bool) {
	line := m.footerLine(row)
	return line, line >= 0 && line < len(m.viewLines())
}

// clickView passes a click to the open view; row is the screen row.
func (m *Model) clickView(row int) (tea.Cmd, bool) {
	c, ok := m.panel.(commands.Clicker)
	if !ok {
		return nil, false
	}
	line, on := m.viewLine(row)
	if !on {
		return nil, false
	}
	out, done := c.Click(m.opts.context(), line)
	return m.closeView(out, done), true
}

// wheelView scrolls the open view when the wheel turns over it; lines
// are positive downward.
func (m *Model) wheelView(row, lines int) bool {
	s, ok := m.panel.(commands.Scroller)
	if !ok {
		return false
	}
	if _, on := m.viewLine(row); !on {
		return false
	}
	return s.Scroll(lines)
}

// refreshInfo rereads the header and status information.
func (m *Model) refreshInfo() {
	if m.opts.Info != nil {
		m.info = m.opts.Info()
	}
}
