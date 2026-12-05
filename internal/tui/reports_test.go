package tui

import (
	"context"
	"iter"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// heldReports is a Reports that holds pending reports until a turn
// takes them, and counts its wakes and interjections.
type heldReports struct {
	ready     chan struct{}
	pending   int
	wakes     int
	waiting   bool
	interject int
}

func newHeldReports() *heldReports { return &heldReports{ready: make(chan struct{}, 1)} }

// end makes a run's report wait, as the router does when a run ends.
func (h *heldReports) end() {
	h.pending++
	select {
	case h.ready <- struct{}{}:
	default:
	}
}

func (h *heldReports) Reports() <-chan struct{} { return h.ready }

func (h *heldReports) Pending() bool { return h.pending > 0 }

func (h *heldReports) Wake(context.Context) iter.Seq2[domain.Chunk, error] {
	h.wakes++
	h.pending = 0
	return func(yield func(domain.Chunk, error) bool) {
		if !yield(domain.RunReported{Run: "r1", Label: "map repo", Status: domain.RunDone, Summary: "3 agents verified\nbranch swarm/r1"}, nil) {
			return
		}
		if yield(domain.TextDelta{Text: "The swarm mapped the repo."}, nil) {
			yield(domain.DoneChunk{}, nil)
		}
	}
}

func (h *heldReports) Interject() bool {
	if !h.waiting {
		return false
	}
	h.interject++
	h.waiting = false
	return true
}

// reportModel is a shell whose agent answers each message with "ok" and
// whose runs' reports come from h, driven as the real program drives
// it; the watcher on h stops with the test.
func reportModel(t *testing.T, h *heldReports) (*Model, *teaexec.Runner) {
	t.Helper()
	m := testModel(t, &script{chunks: []domain.Chunk{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}})
	ctx, cancel := context.WithCancel(context.Background())
	m.opts.Context, m.opts.Reports, m.opts.WakeOnReport = ctx, h, true
	return m, teaexec.New(t, m, func() { cancel(); m.interrupt() })
}

// TestReportWakesAnIdleAgent: a report that arrives while nothing runs
// starts the agent's turn on it at once; the transcript shows the run's
// outcome line and the agent's answer.
func TestReportWakesAnIdleAgent(t *testing.T) {
	h := newHeldReports()
	m, run := reportModel(t, h)
	h.end()
	run.Run(m.watchReports(), func() bool { return h.wakes == 1 && !m.busy() })
	s := screen(m)
	if !strings.Contains(s, "swarm map repo done · 3 agents verified") ||
		strings.Contains(s, "branch swarm/r1") || !strings.Contains(s, "The swarm mapped the repo.") {
		t.Fatalf("wakes %d:\n%s", h.wakes, s)
	}
}

// TestReportWaitsForTheTurn: a report that arrives during a turn waits
// for it to end, then wakes the agent; with swarm.wake_on_report off it
// waits for the user's next message.
func TestReportWaitsForTheTurn(t *testing.T) {
	h := newHeldReports()
	m, run := reportModel(t, h)
	typeText(m, "hello")
	cmd := pressCmd(m, "enter")
	h.end()
	m.Update(reportMsg{})
	if h.wakes != 0 {
		t.Fatal("a busy shell must hold the report")
	}
	run.Run(cmd, func() bool { return h.wakes == 1 && !m.busy() })
	if h.Pending() {
		t.Fatal("the turn's end must wake the agent")
	}

	off := newHeldReports()
	quiet, _ := reportModel(t, off)
	quiet.opts.WakeOnReport = false
	off.end()
	quiet.Update(reportMsg{})
	if off.wakes != 0 || !off.Pending() || quiet.busy() {
		t.Fatal("swarm.wake_on_report false must not wake the agent")
	}
}

// TestMessageEndsAWait: a message sent while the turn waits on a run
// (wait_run) interjects, and goes as soon as that turn ends even though
// the queue holds back after an interrupted turn; with no wait it only
// queues.
func TestMessageEndsAWait(t *testing.T) {
	h := newHeldReports()
	m, run := reportModel(t, h)
	typeText(m, "start")
	cmd := pressCmd(m, "enter")
	typeText(m, "queued")
	press(m, "enter")
	if h.interject != 0 || m.queue.jump {
		t.Fatal("a message with no wait must only queue")
	}
	h.waiting = true
	typeText(m, "how is it going?")
	press(m, "enter")
	if h.interject != 1 || !m.queue.jump || len(m.queue.items) != 2 {
		t.Fatalf("the message must end the wait: interject %d jump %v queue %v", h.interject, m.queue.jump, m.queue.items)
	}
	// The wait returns, the turn ends, and the queue goes.
	run.Run(cmd, func() bool { return len(m.queue.items) == 0 && !m.busy() })
	if len(m.queue.items) != 0 || m.queue.jump || !strings.Contains(screen(m), "how is it going?") {
		t.Fatalf("the user's message must be sent: queue %v\n%s", m.queue.items, screen(m))
	}
}
