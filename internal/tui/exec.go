package tui

import (
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

// editedMsg reports that the editor a command opened has exited.
type editedMsg struct {
	edit commands.Edit
	err  error
}

// editFile hands the terminal to the user's editor on the file, then
// applies the command's follow-up.
func (m *Model) editFile(e commands.Edit) tea.Cmd {
	argv := m.opts.Editor
	if len(argv) == 0 {
		m.transcript.Append(&NoticeEntry{Text: m.opts.Text.NoEditor, Tone: kit.ToneDanger})
		return nil
	}
	args := append(append([]string{}, argv[1:]...), e.Path)
	c := exec.CommandContext(m.opts.context(), argv[0], args...) //nolint:gosec // the editor comes from the user's environment or config
	return tea.ExecProcess(c, func(err error) tea.Msg { return editedMsg{edit: e, err: err} })
}

// onEdited applies what follows an edit.
func (m *Model) onEdited(msg editedMsg) tea.Cmd {
	if msg.edit.Then == nil {
		return nil
	}
	return m.apply(msg.edit.Then(m.opts.context(), msg.err))
}
