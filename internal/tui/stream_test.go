package tui

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// drive runs cmd and every command it leads to, feeding messages back
// into m until nothing is left. Tests turn animations off, so no
// command sleeps.
func drive(m *Model, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

func pressCmd(m *Model, key string) tea.Cmd {
	_, cmd := m.Update(keyMsg(key))
	return cmd
}

// script is a Runner that plays chunks, then err if set. It stops early
// when its context ends, like a real provider.
type script struct {
	chunks []domain.Chunk
	err    error
	calls  int
}

func (s *script) Send(ctx context.Context, _ string) iter.Seq2[domain.Chunk, error] {
	s.calls++
	return func(yield func(domain.Chunk, error) bool) {
		for _, c := range s.chunks {
			if ctx.Err() != nil {
				yield(nil, ctx.Err())
				return
			}
			if !yield(c, nil) {
				return
			}
		}
		if s.err != nil {
			yield(nil, s.err)
		}
	}
}

var toolCall = domain.ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"README.md"}`)}

func fullTurn() *script {
	return &script{chunks: []domain.Chunk{
		domain.ThinkingDelta{Text: "Look at the layout "},
		domain.ThinkingDelta{Text: "before editing."},
		domain.ToolCallChunk{Call: toolCall},
		domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1", Content: "# readme"}},
		domain.TextDelta{Text: "Read the overview. "},
		domain.TextDelta{Text: "Here is the plan."},
		domain.UsageChunk{},
		domain.DoneChunk{},
	}}
}

func submit(m *Model, text string) {
	typeText(m, text)
	drive(m, pressCmd(m, "enter"))
}

func TestStreamedTurnGolden(t *testing.T) {
	m := testModel(t, fullTurn())
	submit(m, "fix the bug")
	golden.Assert(t, "turn_thinking_folded", screen(m))
	press(m, "ctrl+t")
	golden.Assert(t, "turn_thinking_open", screen(m))
}

func TestEachChunkIsOneUpdate(t *testing.T) {
	s := &script{chunks: []domain.Chunk{domain.TextDelta{Text: "one "}, domain.TextDelta{Text: "two "}, domain.TextDelta{Text: "three"}, domain.DoneChunk{}}}
	m := testModel(t, s)
	typeText(m, "go")
	// Run commands one at a time and note the answer after every chunk.
	var seen []string
	queue := []tea.Cmd{pressCmd(m, "enter")}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case chunkMsg:
			_, next := m.Update(msg)
			if m.turn != nil {
				seen = append(seen, m.turn.entry.answer())
			}
			queue = append(queue, next)
		}
	}
	want := []string{"one ", "one two ", "one two three", "one two three"} // the last is the done chunk
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatalf("answer grew %q, want %q", seen, want)
	}
}

func TestThinkingToggles(t *testing.T) {
	m := testModel(t, fullTurn())
	submit(m, "go")
	if strings.Contains(screen(m), "before editing") {
		t.Fatal("thinking must be hidden by default")
	}
	headerRow := func() int {
		for i, r := range strings.Split(screen(m), "\n") {
			if strings.Contains(r, "thinking") && !strings.Contains(r, "before") {
				return i
			}
		}
		t.Fatalf("no thinking header:\n%s", screen(m))
		return -1
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: headerRow()}))
	if !strings.Contains(screen(m), "before editing") {
		t.Fatalf("click must open this block:\n%s", screen(m))
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: headerRow()}))
	if strings.Contains(screen(m), "before editing") {
		t.Fatal("second click closes it")
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: 0}))
	if strings.Contains(screen(m), "before editing") {
		t.Fatal("clicks elsewhere change nothing")
	}
}

func TestToolCardStates(t *testing.T) {
	k := testKit(t)
	text, shown := testModel(t, nil).opts.Text, false
	e := newLiveEntry(&text, &shown)
	now := time.Unix(0, 0)
	e.apply(domain.ToolCallChunk{Call: toolCall}, now)
	render := func() string { return ansi.Strip(strings.Join(e.Lines(k, testWidth), "\n")) }
	if !strings.Contains(render(), "read_file README.md running") {
		t.Fatalf("running card: %q", render())
	}
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c1"}}, now)
	if !strings.Contains(render(), "✓ read_file") || strings.Contains(render(), "running") {
		t.Fatalf("done card: %q", render())
	}
	e.apply(domain.ToolCallChunk{Call: domain.ToolCall{ID: "c2", Name: "write_file"}}, now)
	e.apply(domain.ToolResultChunk{Result: domain.ToolResult{CallID: "c2", IsError: true}}, now)
	if !strings.Contains(render(), "✗ write_file") {
		t.Fatalf("failed card: %q", render())
	}
	e.apply(domain.ToolCallChunk{Call: domain.ToolCall{ID: "c3", Name: "run"}}, now)
	e.finish(stateInterrupted, "")
	if strings.Contains(render(), "running") || !strings.Contains(render(), "✗ run") {
		t.Fatalf("an unfinished tool fails when the turn ends: %q", render())
	}
}

func TestReconnectingIsQuiet(t *testing.T) {
	k := testKit(t)
	text, shown := testModel(t, nil).opts.Text, false
	e := newLiveEntry(&text, &shown)
	e.apply(domain.TextDelta{Text: "partial"}, time.Unix(0, 0))
	e.apply(domain.Reconnecting{Attempt: 2, Max: 6}, time.Unix(0, 0))
	if got := ansi.Strip(strings.Join(e.Lines(k, testWidth), "\n")); !strings.Contains(got, "reconnecting… attempt 2 of 6") {
		t.Fatalf("%q", got)
	}
	e.apply(domain.Resumed{Attempt: 2}, time.Unix(0, 0))
	e.apply(domain.TextDelta{Text: " answer"}, time.Unix(0, 0))
	if got := ansi.Strip(strings.Join(e.Lines(k, testWidth), "\n")); strings.Contains(got, "reconnecting") || !strings.Contains(got, "partial answer") {
		t.Fatalf("resumed: %q", got)
	}
}

func TestFailureOffersRetry(t *testing.T) {
	s := &script{chunks: []domain.Chunk{domain.TextDelta{Text: "half"}}, err: errors.New("upstream unavailable")}
	m := testModel(t, s)
	submit(m, "go")
	if got := screen(m); !strings.Contains(got, "upstream unavailable · ctrl+r to retry") {
		t.Fatalf("soft notice missing:\n%s", got)
	}
	s.err = nil
	s.chunks = []domain.Chunk{domain.TextDelta{Text: "whole"}, domain.DoneChunk{}}
	drive(m, pressCmd(m, "ctrl+r"))
	if s.calls != 2 || !strings.Contains(screen(m), "whole") {
		t.Fatalf("retry must rerun the prompt (calls %d)", s.calls)
	}
}

func TestInterrupt(t *testing.T) {
	s := &script{chunks: []domain.Chunk{domain.TextDelta{Text: "a"}, domain.TextDelta{Text: "b"}, domain.DoneChunk{}}}
	m := testModel(t, s)
	typeText(m, "go")
	cmd := pressCmd(m, "enter")
	m.interrupt() // before the first chunk is pulled
	drive(m, cmd)
	if m.turn != nil || !strings.Contains(screen(m), "// interrupted") {
		t.Fatalf("interrupt:\n%s", screen(m))
	}
}

func TestOneTurnAtATime(t *testing.T) {
	m := testModel(t, fullTurn())
	typeText(m, "first")
	cmd := pressCmd(m, "enter")
	typeText(m, "second")
	press(m, "enter")
	if m.editor.Value() != "second" {
		t.Fatal("a prompt sent during a turn must wait in the editor")
	}
	drive(m, cmd)
}

func TestRiseSettles(t *testing.T) {
	text, shown := testModel(t, nil).opts.Text, false
	e := newLiveEntry(&text, &shown)
	start := time.Unix(0, 0)
	e.apply(domain.TextDelta{Text: "new"}, start)
	if !e.rising {
		t.Fatal("fresh text rises")
	}
	e.tick(start.Add(time.Millisecond), 150*time.Millisecond)
	if !e.rising {
		t.Fatal("still rising inside the window")
	}
	e.tick(start.Add(200*time.Millisecond), 150*time.Millisecond)
	if e.rising {
		t.Fatal("settled after the rise duration")
	}
}

// streamOf is a command's Stream outcome playing s.
func streamOf(s *script) commands.Stream {
	return commands.Stream{Run: func(ctx context.Context) iter.Seq2[domain.Chunk, error] { return s.Send(ctx, "") }}
}

func TestCommandStream(t *testing.T) {
	m := testModel(t, fullTurn())
	compact := &script{chunks: []domain.Chunk{
		domain.TextDelta{Text: "**Goal:** ship the auth refactor."},
		domain.Compacted{Before: 120_345, After: 4_012},
		domain.DoneChunk{},
	}}
	drive(m, m.apply(streamOf(compact)))
	golden.Assert(t, "compact_stream", screen(m))

	auto := &script{chunks: []domain.Chunk{domain.Compacted{Before: 900_000, After: 3_000, Auto: true}}}
	drive(m, m.apply(streamOf(auto)))
	if !strings.Contains(screen(m), "automatically") {
		t.Fatalf("automatic compaction says so:\n%s", screen(m))
	}
}

func TestCommandStreamRetries(t *testing.T) {
	m := testModel(t, fullTurn())
	s := &script{err: errors.New("upstream unavailable")}
	drive(m, m.apply(streamOf(s)))
	s.err = nil
	drive(m, pressCmd(m, "ctrl+r"))
	if s.calls != 2 {
		t.Fatalf("retry reruns the command's stream, not a prompt: %d calls", s.calls)
	}
}

func TestBtwAnswer(t *testing.T) {
	m := testModel(t, fullTurn())
	answer := &script{chunks: []domain.Chunk{domain.TextDelta{Text: "Backoff spreads retries so the upstream can recover."}, domain.DoneChunk{}}}
	m.transcript.Append(&UserEntry{Text: "/btw why back off?"})
	drive(m, m.apply(commands.Batch{streamOf(answer), commands.Notice{Text: "side question · not kept in the conversation"}}))
	golden.Assert(t, "btw_answer", screen(m))
}
