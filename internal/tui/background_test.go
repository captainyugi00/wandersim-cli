package tui

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// swarming is a Runner that shows a swarm's progress, then runs until
// its context ends, recording why.
type swarming struct{ cause error }

func (s *swarming) Send(ctx context.Context, _ string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		defer func() { s.cause = context.Cause(ctx) }()
		if !yield(swarmProgress, nil) {
			return
		}
		<-ctx.Done()
		yield(nil, ctx.Err())
	}
}

// startSwarm submits a prompt and applies the turn's first chunk only;
// the next pull would wait for the swarm.
func startSwarm(t *testing.T, m *Model) {
	t.Helper()
	typeText(m, "go")
	_, cmd := m.Update(keyMsg("enter"))
	if !firstChunk(m, cmd) {
		t.Fatal("no chunk pulled")
	}
}

// firstChunk runs cmd, and batches inside it, until a chunk arrives,
// and applies that chunk alone.
func firstChunk(m *Model, cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	switch msg := cmd().(type) {
	case chunkMsg:
		m.Update(msg)
		return true
	case tea.BatchMsg:
		for _, c := range msg {
			if firstChunk(m, c) {
				return true
			}
		}
	}
	return false
}

// TestBackgroundEndsTheTurnNotTheSwarm: the background key ends a swarm
// turn with domain.ErrBackground as its context's cause, which tells
// the router to keep the run, and says so in the transcript.
func TestBackgroundEndsTheTurnNotTheSwarm(t *testing.T) {
	run := &swarming{}
	m := testModel(t, run)
	startSwarm(t, m)
	if !strings.Contains(screen(m), "ctrl+g runs it in the background") {
		t.Fatalf("a running swarm must hint at the key:\n%s", screen(m))
	}
	m.Update(keyMsg("ctrl+g"))
	if m.turn != nil {
		t.Fatal("the turn must end")
	}
	if !errors.Is(run.cause, domain.ErrBackground) {
		t.Fatalf("cause %v, want ErrBackground", run.cause)
	}
	if s := screen(m); !strings.Contains(s, "running in the background") || strings.Contains(s, "runs it in the background") {
		t.Fatalf("screen:\n%s", s)
	}
}

// TestSwarmCardShowsTheRun: a swarm tool call's line names its run once
// the run has a label. A background run shows no progress, and once its
// call has returned the background key leaves the turn alone.
func TestSwarmCardShowsTheRun(t *testing.T) {
	m := testModel(t, &script{chunks: []domain.Chunk{
		domain.ToolCallChunk{Call: swarmCall},
		domain.SwarmProgress{Call: swarmCall.ID, Label: "refactor session"},
		domain.ToolResultChunk{Result: domain.ToolResult{CallID: swarmCall.ID, Content: "{}"}},
		domain.TextDelta{Text: "it runs"},
	}})
	typeText(m, "go")
	_, cmd := m.Update(keyMsg("enter"))
	for range 4 {
		if !firstChunk(m, cmd) {
			t.Fatal("no chunk pulled")
		}
		cmd = m.turn.pull()
	}
	s := screen(m)
	if !strings.Contains(s, "✓ swarm refactor session") || strings.Contains(s, "refactor the session package") ||
		strings.Contains(s, "in the background") {
		t.Fatalf("the card names the run, with no progress or hint:\n%s", s)
	}
	m.Update(keyMsg("ctrl+g"))
	if m.turn == nil {
		t.Fatal("a turn whose swarm call returned must keep running")
	}
	m.endTurn(stateInterrupted, "")
}

// TestBackgroundIgnoresPlainTurns: without a swarm the key does nothing.
func TestBackgroundIgnoresPlainTurns(t *testing.T) {
	m := testModel(t, &script{chunks: []domain.Chunk{domain.TextDelta{Text: "hi"}}})
	typeText(m, "go")
	m.Update(keyMsg("enter"))
	if m.turn == nil {
		t.Fatal("turn not started")
	}
	m.Update(keyMsg("ctrl+g"))
	if m.turn == nil {
		t.Fatal("a turn without a swarm must keep running")
	}
	m.endTurn(stateInterrupted, "")
}
