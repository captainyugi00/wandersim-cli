package tui

import (
	"context"
	"iter"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Reports are the reports of runs the main agent started and went on
// beside the conversation (the swarm router). When one ends its report
// waits; an idle shell gives the agent a turn on it at once, a busy one
// when its turn ends.
type Reports interface {
	// Reports is signalled when a report starts to wait; one signal may
	// stand for several. Pending says whether any still waits.
	Reports() <-chan struct{}
	Pending() bool
	// Wake runs the main agent's turn on the waiting reports.
	Wake(ctx context.Context) iter.Seq2[domain.Chunk, error]
	// Interject tells a turn waiting on a run (wait_run) that the user
	// spoke; it reports whether one was waiting.
	Interject() bool
}

// reportMsg says a run's report waits.
type reportMsg struct{}

// watchReports waits, off the update loop, for the next report.
func (m *Model) watchReports() tea.Cmd {
	r := m.opts.Reports
	if r == nil {
		return nil
	}
	ready, ctx := r.Reports(), m.opts.context()
	return func() tea.Msg {
		select {
		case <-ready:
			return reportMsg{}
		case <-ctx.Done():
			return nil
		}
	}
}

// onReport wakes the agent if it is idle, and watches for the next one.
func (m *Model) onReport() tea.Cmd {
	return tea.Batch(m.wake(), m.watchReports())
}

// wake starts the main agent's turn on the waiting reports, when
// swarm.wake_on_report lets it and nothing runs. A busy shell wakes it
// when its turn ends, after the queue.
func (m *Model) wake() tea.Cmd {
	r := m.opts.Reports
	if r == nil || !m.opts.WakeOnReport || m.busy() || !r.Pending() {
		return nil
	}
	return m.stream(r.Wake)
}

// woken wakes the agent after a turn that ended in state, unless it
// failed or the user stopped it: a report then waits for their next
// message.
func (m *Model) woken(state turnState) tea.Cmd {
	if state != stateDone && state != stateBackground {
		return nil
	}
	return m.wake()
}

// interjects ends a turn's wait on a run when the user sends a
// message: the message goes first once the turn ends.
func (m *Model) interjects() bool {
	return m.opts.Reports != nil && m.opts.Reports.Interject()
}
