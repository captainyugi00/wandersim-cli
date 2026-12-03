package tui

import (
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

// viewKey sends a key to the open view. Every key belongs to the view
// while it is open, except quitting.
func (m *Model) viewKey(msg tea.KeyPressMsg, act Action, bound bool) (tea.Cmd, bool) {
	if bound && act == ActQuit {
		return nil, false
	}
	if nav, ok := navFor[act]; ok && bound {
		out, done := m.panel.Nav(m.opts.context(), nav)
		if done {
			return m.closeView(out, done), true
		}
		return m.preview(), true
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
	m.panel = nil
	if out == nil {
		return nil
	}
	return m.apply(out)
}

// viewLines renders the open view above the prompt.
func (m *Model) viewLines() []string {
	if m.panel == nil {
		return nil
	}
	return m.panel.Lines(m.opts.Kit, m.width)
}

// clickView passes a click to the open view; row is the screen row.
func (m *Model) clickView(row int) (tea.Cmd, bool) {
	c, ok := m.panel.(commands.Clicker)
	if !ok {
		return nil, false
	}
	line := row - (transcriptTop + m.transcriptHeight() + 1)
	if line < 0 || line >= len(m.viewLines()) {
		return nil, false
	}
	out, done := c.Click(m.opts.context(), line)
	return m.closeView(out, done), true
}

// refreshInfo rereads the header and status information.
func (m *Model) refreshInfo() {
	if m.opts.Info != nil {
		m.info = m.opts.Info()
	}
}
