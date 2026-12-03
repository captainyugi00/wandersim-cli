package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

var loopClock = time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)

// pausedLoop is a model whose loop wake-ups are recorded, not sent.
func pausedLoop(t *testing.T, s *script) (*Model, *[]time.Duration) {
	t.Helper()
	m := testModel(t, s)
	m.opts.Now = func() time.Time { return loopClock }
	var waits []time.Duration
	m.opts.After = func(d time.Duration, _ tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return nil
	}
	return m, &waits
}

func done() *script {
	return &script{chunks: []domain.Chunk{domain.TextDelta{Text: "all green"}, domain.DoneChunk{}}}
}

func TestLoopInterval(t *testing.T) {
	s := done()
	m, waits := pausedLoop(t, s)
	drive(m, m.apply(commands.Loop{Prompt: "check the build", Every: 5 * time.Minute, Gap: time.Second, MaxRuns: 5}))
	if s.calls != 1 || len(*waits) != 1 || (*waits)[0] != 5*time.Minute {
		t.Fatalf("runs at once, then waits the interval: calls %d waits %v", s.calls, *waits)
	}
	golden.Assert(t, "loop_waiting", screen(m))

	drive(m, func() tea.Msg { return loopMsg{gen: m.loop.gen} })
	if s.calls != 2 || m.loop.runs != 2 {
		t.Fatalf("the wake-up runs it again: %d", s.calls)
	}
	gen := m.loop.gen
	m.apply(commands.LoopStop{})
	drive(m, func() tea.Msg { return loopMsg{gen: gen} })
	if m.loop != nil || s.calls != 2 || !strings.Contains(screen(m), "loop stopped after 2 runs") {
		t.Fatalf("stop ends it and stale wake-ups do nothing:\n%s", screen(m))
	}
}

func TestLoopSelfPacedFinishes(t *testing.T) {
	s := done()
	m := testModel(t, s)
	var waits []time.Duration
	m.opts.After = func(d time.Duration, msg tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return func() tea.Msg { return msg }
	}
	drive(m, m.apply(commands.Loop{Prompt: "next", Gap: 30 * time.Second, MaxRuns: 3}))
	if s.calls != 3 || m.loop != nil || !strings.Contains(screen(m), "loop finished: 3 runs") {
		t.Fatalf("stops at the run cap: %d\n%s", s.calls, screen(m))
	}
	if len(waits) != 2 || waits[0] != 30*time.Second {
		t.Fatalf("waits the gap between runs: %v", waits)
	}
}

func TestLoopHaltsOnFailure(t *testing.T) {
	s := &script{err: errors.New("upstream unavailable")}
	m, waits := pausedLoop(t, s)
	drive(m, m.apply(commands.Loop{Prompt: "x", Gap: time.Second, MaxRuns: 5}))
	if m.loop != nil || len(*waits) != 0 || !strings.Contains(screen(m), "loop stopped after run 1") {
		t.Fatalf("a failed run ends the loop:\n%s", screen(m))
	}
	m.apply(commands.LoopStop{})
	if !strings.Contains(screen(m), "no loop is running") {
		t.Fatal("stopping nothing says so")
	}
}
