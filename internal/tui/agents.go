package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// openAgents opens /agents from its key, without echoing a command
// line into the transcript.
func (m *Model) openAgents() tea.Cmd {
	if m.opts.Commands == nil {
		return nil
	}
	out, err := m.opts.Commands.Run(m.opts.context(), commands.Prefix+string(commands.AgentsName))
	if err != nil {
		m.transcript.Append(&NoticeEntry{Text: m.commandError(err), Tone: kit.ToneDanger})
		return nil
	}
	return m.apply(out)
}
