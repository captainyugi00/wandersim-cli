package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// openCommand runs a command from its key, such as /agents, without
// echoing a command line into the transcript.
func (m *Model) openCommand(name commands.Name) tea.Cmd {
	if m.opts.Commands == nil {
		return nil
	}
	out, err := m.opts.Commands.Run(m.opts.context(), commands.Prefix+string(name))
	if err != nil {
		m.transcript.Append(&NoticeEntry{Text: m.commandError(err), Tone: kit.ToneDanger})
		return nil
	}
	return m.apply(out)
}
