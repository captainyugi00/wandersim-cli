package tui

import (
	"context"
	"iter"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// classSet is a command set with one command of each kind the shell
// treats differently while a turn runs.
func classSet(t *testing.T) *commands.Set {
	t.Helper()
	cat := commands.Catalogue{
		"status":  {Description: "show the session", Class: commands.ClassInstant},
		"usage":   {Description: "show the spend", Class: commands.ClassInstant},
		"agents":  {Description: "show the agents", Class: commands.ClassInstant},
		"btw":     {Description: "ask a side question", Class: commands.ClassInstant, Args: []commands.Arg{{Name: "question", Kind: commands.ArgText}}},
		"compact": {Description: "summarise the context", Class: commands.ClassAfterTurn},
		"clear":   {Description: "start a fresh context", Class: commands.ClassAfterTurn},
	}
	notice := func(name commands.Name) commands.Command {
		return commands.Func{N: name, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Notice{Text: "ran " + string(name), Tone: kit.ToneMuted}
		}}
	}
	open := func(name commands.Name) commands.Command {
		return commands.Func{N: name, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Open{View: &listView{}}
		}}
	}
	btw := commands.Func{N: "btw", F: func(_ context.Context, spec commands.Spec, inv commands.Invocation) commands.Outcome {
		q := inv.Arg(spec, "question")
		return commands.Stream{Aside: true, Run: func(context.Context) iter.Seq2[domain.Chunk, error] {
			return func(yield func(domain.Chunk, error) bool) {
				_ = yield(domain.TextDelta{Text: "aside on " + q}, nil) && yield(domain.DoneChunk{}, nil)
			}
		}}
	}}
	set, err := commands.NewSet(cat, open("status"), open("agents"), notice("usage"), btw, notice("compact"), notice("clear"))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestInstantWhileBusy(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	m.opts.Commands = classSet(t)
	queueText(m, "enter", "/status")
	if m.panel == nil || !m.busy() || len(m.queue.items) != 0 {
		t.Fatalf("an instant view opens at once over the running turn: panel %v busy %v queue %q", m.panel != nil, m.busy(), m.queue.items)
	}
	if !strings.Contains(screen(m), "pick one") {
		t.Fatalf("the view shows:\n%s", screen(m))
	}
	finish()
	if !slices.Equal(r.sent, []string{"first"}) || m.busy() || m.panel == nil {
		t.Fatalf("the turn streams on under the view: sent %q busy %v", r.sent, m.busy())
	}
	press(m, "esc")
	out := screen(m)
	if !strings.Contains(out, "answer to first") || strings.Contains(out, "interrupted") {
		t.Fatalf("an instant command leaves the turn alone:\n%s", out)
	}
}

func TestAfterTurnWhileBusy(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	m.opts.Commands = classSet(t)
	queueText(m, "enter", "/compact")
	if !slices.Equal(m.queue.items, []string{"/compact"}) || strings.Contains(screen(m), "ran compact") {
		t.Fatalf("an after_turn command waits: %q\n%s", m.queue.items, screen(m))
	}
	if !strings.Contains(screen(m), "/compact "+m.opts.Kit.Glyphs().Separator+" "+m.opts.Text.WaitsForTurn) {
		t.Fatalf("its queue row says it waits:\n%s", screen(m))
	}
	finish()
	if !strings.Contains(screen(m), "ran compact") || len(m.queue.items) != 0 {
		t.Fatalf("it runs once the turn ends:\n%s", screen(m))
	}
}

func TestQueuedCommandsKeepOrder(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	m.opts.Commands = classSet(t)
	queueText(m, "enter", "second", "/clear", "/usage", "third")
	if !slices.Equal(m.queue.items, []string{"second", "/clear", "third"}) || !strings.Contains(screen(m), "ran usage") {
		t.Fatalf("only the after_turn command queues: %q", m.queue.items)
	}
	finish()
	m.Update(tea.WindowSizeMsg{Width: testWidth, Height: 3 * testHeight})
	out := screen(m)
	if !slices.Equal(r.sent, []string{"first", "second", "third"}) {
		t.Fatalf("prompts go in order: %q", r.sent)
	}
	second, clear, third := strings.Index(out, "answer to second"), strings.Index(out, "ran clear"), strings.Index(out, "> third")
	if second < 0 || clear < second || third < clear {
		t.Fatalf("the queued command runs between the prompts it was queued between:\n%s", out)
	}
}

func TestAsideStreamsBesideTheTurn(t *testing.T) {
	r := &recorder{}
	m, finish := busyModel(t, r)
	m.opts.Commands = classSet(t)
	typeText(m, "/btw why")
	drive(m, pressCmd(m, "enter"))
	out := screen(m)
	if !strings.Contains(out, "aside on why") || !m.busy() || len(m.asides) != 0 {
		t.Fatalf("/btw answers beside the running turn: busy %v asides %d\n%s", m.busy(), len(m.asides), out)
	}
	if len(m.queue.items) != 0 || strings.Contains(out, m.opts.Text.Busy) {
		t.Fatalf("nothing waits: %q\n%s", m.queue.items, out)
	}
	finish()
	if !slices.Equal(r.sent, []string{"first"}) || !strings.Contains(screen(m), "answer to first") {
		t.Fatalf("the turn finishes as it would have: %q\n%s", r.sent, screen(m))
	}
}

func TestEscStopsAsidesOnceTheTurnIsGone(t *testing.T) {
	m := testModel(t, fullTurn())
	cmd := m.streamAside(func(ctx context.Context) iter.Seq2[domain.Chunk, error] {
		return func(yield func(domain.Chunk, error) bool) {
			<-ctx.Done()
			yield(nil, ctx.Err())
		}
	})
	press(m, "esc")
	drive(m, cmd)
	if len(m.asides) != 0 || !strings.Contains(screen(m), "interrupted") {
		t.Fatalf("esc stops a side stream when no turn runs:\n%s", screen(m))
	}
}

func TestPaletteTagsWaitingCommands(t *testing.T) {
	m, finish := busyModel(t, &recorder{})
	m.opts.Commands = classSet(t)
	typeText(m, "/")
	golden.Assert(t, "palette_busy", screen(m))
	finish()
	if strings.Contains(screen(m), m.opts.Text.WaitsForTurn) {
		t.Fatalf("with nothing running no command waits:\n%s", screen(m))
	}
}
