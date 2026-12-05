package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// queue holds what was sent while a turn ran, oldest first. It is shell
// state only: a message reaches the transcript, and the session, when it
// is sent, and the queue does not outlive the process.
type queue struct {
	items []string
	// jump is set by send-now: the turn was interrupted to send the
	// first item, so it goes whatever the drain policy says.
	jump bool
}

// busy reports whether a turn runs, so prompts wait in the queue.
func (m *Model) busy() bool { return m.turn != nil }

// send handles the prompt on enter (now false) or send-now (now true).
// With nothing running both send it. While a turn runs, enter queues it
// and send-now interrupts the turn and sends it ahead of the queue.
// Instant commands run at once either way; after_turn ones queue like
// prompts.
func (m *Model) send(now bool) tea.Cmd {
	text := strings.TrimSpace(m.editor.Value())
	if text == "" {
		return m.sendEmpty(now)
	}
	queued := m.busy() && !m.instant(text)
	if queued && !now && len(m.queue.items) >= m.opts.UI.Queue.Max {
		m.transcript.Append(&NoticeEntry{Text: fmt.Sprintf(m.opts.Text.QueueFull, len(m.queue.items), m.keyName(ActUnqueue)), Tone: kit.ToneMuted})
		return nil
	}
	m.remember(text)
	switch {
	case !queued:
		return tea.Batch(m.resetCaret(), m.run(text))
	case now:
		m.queue.items = append([]string{text}, m.queue.items...)
		m.queue.jump = true
		m.interrupt()
	default:
		m.queue.items = append(m.queue.items, text)
		// A turn waiting on a run ends its wait when the user speaks:
		// the message then goes as soon as the turn ends.
		if m.interjects() {
			m.queue.jump = true
		}
	}
	return m.resetCaret()
}

// sendEmpty handles enter or send-now on an empty prompt: send-now
// interrupts a turn to send the next queued message, and with nothing
// running either key resumes a queue a failed turn held back.
func (m *Model) sendEmpty(now bool) tea.Cmd {
	switch {
	case len(m.queue.items) == 0:
	case !m.busy():
		m.queue.jump = true
		return m.drain(stateDone)
	case now:
		m.queue.jump = true
		m.interrupt()
	}
	return nil
}

// isCommand reports whether text is a slash command the shell runs.
func (m *Model) isCommand(text string) bool {
	return m.opts.Commands != nil && commands.IsCommand(text)
}

// instant reports whether text is a command that runs at once, even
// while a turn runs (class instant in commands.json).
func (m *Model) instant(text string) bool {
	return m.isCommand(text) && !m.opts.Commands.Class(text).Waits()
}

// waitsTag is the dim tag after a command that waits for the turn, in
// the palette and the queue; empty when nothing runs or text does not
// wait.
func (m *Model) waitsTag(text string) string {
	if !m.busy() || !m.isCommand(text) || m.instant(text) {
		return ""
	}
	return m.opts.Text.WaitsForTurn
}

// remember adds a sent prompt to the history and clears the editor.
func (m *Model) remember(text string) {
	m.freezeHero()
	m.history = append(m.history, text)
	if over := len(m.history) - m.opts.UI.HistorySize; over > 0 {
		m.history = m.history[over:]
	}
	m.recall, m.draft = len(m.history), ""
	m.editor.Reset()
	m.syncPalette()
}

// run sends text now: a command runs, a prompt starts a turn.
func (m *Model) run(text string) tea.Cmd {
	m.transcript.Bottom()
	if m.isCommand(text) {
		return m.runCommand(text)
	}
	m.transcript.Append(&UserEntry{Text: text})
	return m.startTurn(text)
}

// drains reports whether a turn that ended in state sends the next
// queued message.
func (m *Model) drains(state turnState) bool {
	switch m.opts.UI.Queue.Drain {
	case config.DrainAlways:
		return true
	case config.DrainSuccess:
		// A swarm sent to the background ended its turn as planned.
		return state == stateDone || state == stateBackground
	}
	return false
}

// drain sends queued messages in order once a turn has ended: commands
// run one after another until one starts a turn, which the next drain
// follows. A turn that failed or was interrupted holds the rest back,
// unless the drain policy says otherwise or send-now interrupted it.
func (m *Model) drain(state turnState) tea.Cmd {
	jump := m.queue.jump
	m.queue.jump = false
	if !jump && !m.drains(state) {
		return nil
	}
	var cmds []tea.Cmd
	for len(m.queue.items) > 0 && !m.busy() {
		text := m.queue.items[0]
		m.queue.items = m.queue.items[1:]
		cmds = append(cmds, m.run(text))
	}
	return tea.Batch(cmds...)
}

// unqueue takes the last queued message off the queue, returning it.
func (m *Model) unqueue() (string, bool) {
	n := len(m.queue.items)
	if n == 0 {
		return "", false
	}
	text := m.queue.items[n-1]
	m.queue.items = m.queue.items[:n-1]
	return text, true
}

// editQueued pulls the last queued message back into the empty editor.
// It reports whether there was one; without one, up recalls history.
func (m *Model) editQueued() bool {
	if !m.editor.Empty() || m.recall != len(m.history) {
		return false
	}
	text, ok := m.unqueue()
	if ok {
		m.editor.SetValue(text)
	}
	return ok
}

// keyName is the first key bound to act, for hints.
func (m *Model) keyName(act Action) string {
	if keys := m.opts.Keys.Keys(act); len(keys) > 0 {
		return keys[0]
	}
	return act.String()
}

// placeholder is the prompt's hint: how to queue and interrupt while a
// turn runs, how to start otherwise. A question card has its own hint.
func (m *Model) placeholder() string {
	if !m.busy() || m.turn.asking != nil {
		return m.opts.Text.Placeholder
	}
	return fmt.Sprintf(m.opts.Text.PlaceholderBusy, m.keyName(ActSubmit), m.keyName(ActSendNow), m.keyName(ActInterrupt))
}

// queueLines renders the queue above the prompt: a title with its keys,
// then the first messages, numbered in the order they will be sent.
func (m *Model) queueLines() []string {
	items := m.queue.items
	if len(items) == 0 {
		return nil
	}
	k, t := m.opts.Kit, m.opts.Text
	title := k.Paint(kit.TonePrimary, k.Glyphs().Section) + " " + k.Paint(kit.ToneStrong, fmt.Sprintf(t.QueueTitle, len(items))) + " " +
		k.Paint(kit.ToneMuted, "("+fmt.Sprintf(t.QueueHint, m.keyName(ActUp), m.keyName(ActUnqueue), m.keyName(ActClearQueue))+")")
	out := []string{k.Truncate(title, m.width)}
	shown := min(len(items), m.opts.UI.Queue.Rows)
	width := kit.Width(fmt.Sprint(len(items)))
	for i, text := range items[:shown] {
		num := fmt.Sprintf("%*d", width, i+1)
		line := "  " + k.Paint(kit.ToneDim, num) + " " + k.Paint(kit.ToneText, strings.Join(strings.Fields(text), " "))
		if tag := m.waitsTag(text); tag != "" {
			line += " " + k.Paint(kit.ToneDim, k.Glyphs().Separator+" "+tag)
		}
		out = append(out, k.Truncate(line, m.width))
	}
	if more := len(items) - shown; more > 0 {
		out = append(out, k.Paint(kit.ToneDim, "  "+fmt.Sprintf(t.QueueMore, more)))
	}
	return out
}
