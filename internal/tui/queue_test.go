package tui

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// recorder is a Runner that answers each prompt with its own text and
// records what it was sent. Prompts in fail end with an error.
type recorder struct {
	sent []string
	fail map[string]bool
}

func (r *recorder) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	r.sent = append(r.sent, text)
	return func(yield func(domain.Chunk, error) bool) {
		chunks := []domain.Chunk{domain.TextDelta{Text: "answer to " + text}, domain.DoneChunk{}}
		for i, c := range chunks {
			switch {
			case ctx.Err() != nil:
				yield(nil, ctx.Err())
				return
			case i > 0 && r.fail[text]:
				yield(nil, errors.New("upstream unavailable"))
				return
			}
			if !yield(c, nil) {
				return
			}
		}
	}
}

// busyModel starts the turn for "first" and returns the command that
// plays it; the turn runs until the test drives that command.
func busyModel(t *testing.T, r *recorder) (*Model, func()) {
	t.Helper()
	m := testModel(t, r)
	typeText(m, "first")
	cmd := pressCmd(m, "enter")
	if !m.busy() {
		t.Fatal("enter starts a turn")
	}
	return m, func() { drive(m, cmd) }
}

// queueText types each text and presses key after it.
func queueText(m *Model, key string, texts ...string) {
	for _, text := range texts {
		typeText(m, text)
		press(m, key)
	}
}

func TestQueueDrainsInOrder(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	queueText(m, "enter", "second", "third")
	if !slices.Equal(m.queue.items, []string{"second", "third"}) || !m.editor.Empty() {
		t.Fatalf("enter during a turn queues: %q, editor %q", m.queue.items, m.editor.Value())
	}
	if strings.Contains(screen(m), "> second") {
		t.Fatal("a queued message stays out of the transcript until it is sent")
	}
	golden.Assert(t, "queue_list", screen(m))
	finish()
	if !slices.Equal(r.sent, []string{"first", "second", "third"}) || len(m.queue.items) != 0 || m.busy() {
		t.Fatalf("the queue drains in order, one turn each: %q, left %q", r.sent, m.queue.items)
	}
	if !strings.Contains(screen(m), "answer to third") {
		t.Fatalf("each queued message is its own turn:\n%s", screen(m))
	}
}

func TestQueueOverflowsAndFills(t *testing.T) {
	m, finish := busyModel(t, &recorder{})
	q := m.opts.UI.Queue
	for i := range q.Max {
		queueText(m, "enter", "message "+string(rune('a'+i%26)))
	}
	golden.Assert(t, "queue_overflow", screen(m))
	queueText(m, "enter", "one too many")
	if len(m.queue.items) != q.Max || m.editor.Value() != "one too many" {
		t.Fatalf("a full queue keeps the draft: %d queued, editor %q", len(m.queue.items), m.editor.Value())
	}
	if !strings.Contains(screen(m), "the queue is full") {
		t.Fatalf("a full queue says so:\n%s", screen(m))
	}
	finish()
}

func TestQueueHeldAfterFailureOrInterrupt(t *testing.T) {
	r := &recorder{fail: map[string]bool{"first": true}}
	m, finish := busyModel(t, r)
	queueText(m, "enter", "second", "third")
	finish()
	if !slices.Equal(r.sent, []string{"first"}) || len(m.queue.items) != 2 {
		t.Fatalf("a failed turn holds the queue back: sent %q, queued %q", r.sent, m.queue.items)
	}
	drive(m, pressCmd(m, "enter"))
	if !slices.Equal(r.sent, []string{"first", "second", "third"}) {
		t.Fatalf("enter on an empty prompt resumes the queue: %q", r.sent)
	}

	r = &recorder{}
	m, finish = busyModel(t, r)
	queueText(m, "enter", "second")
	press(m, "esc")
	finish()
	if !slices.Equal(r.sent, []string{"first"}) || len(m.queue.items) != 1 {
		t.Fatalf("an interrupted turn holds the queue back: sent %q, queued %q", r.sent, m.queue.items)
	}
}

func TestQueueDrainAlways(t *testing.T) {
	r := &recorder{fail: map[string]bool{"first": true}}
	m, finish := busyModel(t, r)
	m.opts.UI.Queue.Drain = config.DrainAlways
	queueText(m, "enter", "second")
	finish()
	if !slices.Equal(r.sent, []string{"first", "second"}) {
		t.Fatalf("drain always sends after a failure too: %q", r.sent)
	}
}

func TestSendNow(t *testing.T) {
	for _, key := range []string{"ctrl+enter", "alt+enter"} {
		t.Run(key, func(t *testing.T) {
			r := &recorder{}
			m, finish := busyModel(t, r)
			m.Update(m.turn.pull()()) // the first chunk of the answer arrives
			queueText(m, "enter", "later")
			queueText(m, key, "urgent")
			finish()
			if !slices.Equal(r.sent, []string{"first", "urgent", "later"}) {
				t.Fatalf("send-now interrupts and goes ahead of the queue: %q", r.sent)
			}
			// A tall screen, so the whole exchange shows.
			m.Update(tea.WindowSizeMsg{Width: testWidth, Height: 2 * testHeight})
			if !strings.Contains(screen(m), "answer to first") {
				t.Fatalf("the interrupted answer stays in the transcript:\n%s", screen(m))
			}
		})
	}
}

func TestSendNowWithEmptyPromptSendsNextQueued(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	queueText(m, "enter", "second", "third")
	press(m, "ctrl+enter")
	if !m.turn.interrupted {
		t.Fatal("send-now on an empty prompt interrupts for the queue")
	}
	finish()
	if !slices.Equal(r.sent, []string{"first", "second", "third"}) {
		t.Fatalf("the queue goes on after the interrupt: %q", r.sent)
	}
}

func TestSendNowIdleIsEnter(t *testing.T) {
	r := &recorder{}
	m := testModel(t, r)
	typeText(m, "one")
	drive(m, pressCmd(m, "ctrl+enter"))
	typeText(m, "two")
	drive(m, pressCmd(m, "alt+enter"))
	if !slices.Equal(r.sent, []string{"one", "two"}) {
		t.Fatalf("with nothing running send-now sends: %q", r.sent)
	}
	typeText(m, "a")
	press(m, "shift+enter")
	typeText(m, "b")
	if m.editor.Value() != "a\nb" {
		t.Fatalf("shift+enter still starts a new line: %q", m.editor.Value())
	}
}

func TestQueueEditAndRemove(t *testing.T) {
	m, finish := busyModel(t, &recorder{})
	queueText(m, "enter", "a", "b", "c")
	press(m, "up")
	if m.editor.Value() != "c" || !slices.Equal(m.queue.items, []string{"a", "b"}) {
		t.Fatalf("up on an empty prompt takes back the last queued: %q, %q", m.editor.Value(), m.queue.items)
	}
	typeText(m, "!")
	press(m, "enter")
	if !slices.Equal(m.queue.items, []string{"a", "b", "c!"}) {
		t.Fatalf("the edit queues again: %q", m.queue.items)
	}
	press(m, "ctrl+x")
	if !slices.Equal(m.queue.items, []string{"a", "b"}) {
		t.Fatalf("ctrl+x drops the last: %q", m.queue.items)
	}
	press(m, "alt+x")
	if len(m.queue.items) != 0 {
		t.Fatalf("alt+x clears: %q", m.queue.items)
	}
	press(m, "up")
	if m.editor.Value() != "c!" {
		t.Fatalf("with the queue empty, up walks the history: %q", m.editor.Value())
	}
	finish()
}

func TestQueueCommands(t *testing.T) {
	cat := commands.Catalogue{
		"help":  {Description: "list commands", Class: commands.ClassInstant},
		"clear": {Description: "start a fresh context"},
	}
	ran := func(name commands.Name) commands.Command {
		return commands.Func{N: name, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Notice{Text: "ran " + string(name), Tone: kit.ToneMuted}
		}}
	}
	set, err := commands.NewSet(cat, ran("help"), ran("clear"))
	if err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	m, finish := busyModel(t, r)
	m.opts.Commands = set
	queueText(m, "enter", "/clear", "/help", "after")
	if !strings.Contains(screen(m), "ran help") || strings.Contains(screen(m), "ran clear") {
		t.Fatalf("an instant command runs at once, after_turn ones wait:\n%s", screen(m))
	}
	if !slices.Equal(m.queue.items, []string{"/clear", "after"}) {
		t.Fatalf("queued: %q", m.queue.items)
	}
	finish()
	if !strings.Contains(screen(m), "ran clear") || !slices.Equal(r.sent, []string{"first", "after"}) {
		t.Fatalf("queued commands run in order with the prompts: %q\n%s", r.sent, screen(m))
	}
}
