package tui

import (
	"context"
	"iter"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// harness drives a shell with a question-asking runner.
type harness struct {
	*teaexec.Runner
	m *Model
}

func (h harness) press(key string) { h.Send(keyMsg(key), h.asking) }

func (h harness) answer(key string) { h.Send(keyMsg(key), h.idle) }

func (h harness) asking() bool { return h.m.turn != nil && h.m.turn.asking != nil }

func (h harness) idle() bool { return h.m.turn == nil }

// gated is a Runner whose one tool call needs consent, like the real
// chat loop behind a permission gate.
type gated struct {
	prompts *Prompts
	// req is the question; zero asks about writeCall.
	req permission.Request
}

var writeCall = domain.ToolCall{ID: "w1", Name: "write_file", Args: []byte(`{"path":"main.go"}`)}

func (g gated) Send(ctx context.Context, _ string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if !yield(domain.ToolCallChunk{Call: writeCall}, nil) {
			return
		}
		req := g.req
		if req.Call.Name == "" {
			req = permission.Request{Agent: "main", Call: writeCall, Effect: domain.EffectWrite}
		}
		d, err := g.prompts.Ask(ctx, req)
		if err != nil {
			yield(nil, err)
			return
		}
		res := domain.ToolResult{CallID: writeCall.ID, Content: "ok", IsError: !d.Allowed()}
		if !yield(domain.ToolResultChunk{Result: res}, nil) {
			return
		}
		yield(domain.TextDelta{Text: "answer was " + d.String()}, nil)
	}
}

func gatedModel(t *testing.T) (*Model, harness) {
	t.Helper()
	return askingModel(t, permission.Request{})
}

func askingModel(t *testing.T, req permission.Request) (*Model, harness) {
	t.Helper()
	prompts := NewPrompts()
	m := testModel(t, gated{prompts: prompts, req: req})
	m.opts.Prompts = prompts
	h := harness{m: m, Runner: teaexec.New(t, m, func() { m.interrupt() })}
	press(m, "g", "o")
	h.Send(keyMsg("enter"), h.asking)
	return m, h
}

func TestPermissionCardGolden(t *testing.T) {
	m, r := gatedModel(t)
	if !r.asking() {
		t.Fatal("the turn must stop at a question")
	}
	golden.Assert(t, "permission_open", screen(m))
	r.press("down")
	golden.Assert(t, "permission_moved", screen(m))
	r.answer("enter")
	golden.Assert(t, "permission_answered", screen(m))
}

func TestPermissionAnswers(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want domain.Decision
		line string
	}{
		{"enter takes the selection", []string{"enter"}, domain.AllowOnce, "allowed once"},
		{"arrows move", []string{"down", "enter"}, domain.AllowAlways, "always allowed"},
		{"arrows wrap", []string{"up", "enter"}, domain.Deny, "denied"},
		{"digits answer", []string{"3"}, domain.Deny, "denied"},
		{"esc denies", []string{"esc"}, domain.Deny, "denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, r := gatedModel(t)
			last := len(tt.keys) - 1
			for _, k := range tt.keys[:last] {
				r.press(k)
			}
			r.answer(tt.keys[last])
			s := screen(m)
			if !strings.Contains(s, "answer was "+tt.want.String()) || !strings.Contains(s, tt.line) {
				t.Fatalf("want %v:\n%s", tt.want, s)
			}
		})
	}
}

func TestPermissionKeysStayInTheCard(t *testing.T) {
	m, r := gatedModel(t)
	r.press("x")
	r.press("down")
	if m.editor.Value() != "" || !r.asking() {
		t.Fatalf("typing must not reach the prompt while a question is open: %q", m.editor.Value())
	}
	r.answer("1")
}

func TestPermissionClick(t *testing.T) {
	m, r := gatedModel(t)
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(ansi.Strip(l), "deny") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("no deny option:\n%s", screen(m))
	}
	r.Send(tea.MouseClickMsg(tea.Mouse{X: 6, Y: row}), r.idle)
	if !strings.Contains(screen(m), "answer was deny") {
		t.Fatalf("click must answer:\n%s", screen(m))
	}
}

func TestPermissionUnansweredWhenTurnEnds(t *testing.T) {
	m, r := gatedModel(t)
	m.turn.cancel() // the shell's context ends, as on quit
	r.Run(nil, r.idle)
	if !strings.Contains(screen(m), "not answered") {
		t.Fatalf("an open question must close when the turn ends:\n%s", screen(m))
	}
}

func TestSiteQuestions(t *testing.T) {
	click := domain.ToolCall{ID: "w1", Name: "browser_click", Args: []byte(`{"ref":"3"}`)}
	site := permission.Request{Agent: "main", Call: click, Effect: domain.EffectNet, PerSite: true, Site: "shop.test"}
	m, r := askingModel(t, site)
	s := ansi.Strip(screen(m))
	if !strings.Contains(s, "Let browser_click act on shop.test?") || !strings.Contains(s, "always allow shop.test this session") {
		t.Fatalf("site question:\n%s", s)
	}
	r.press("down")
	r.answer("enter")
	if !strings.Contains(screen(m), "answer was allow_always") {
		t.Fatalf("always for the site:\n%s", screen(m))
	}

	confirm := site
	confirm.Note = "submit a form"
	m, r = askingModel(t, confirm)
	s = ansi.Strip(screen(m))
	if !strings.Contains(s, "browser_click on shop.test will submit a form. Go ahead?") || strings.Contains(s, "always") {
		t.Fatalf("a confirmation is once or never:\n%s", s)
	}
	r.press("3")
	if !r.asking() {
		t.Fatal("there is no third choice")
	}
	r.answer("2")
	if !strings.Contains(screen(m), "answer was deny") {
		t.Fatalf("2 denies:\n%s", screen(m))
	}
}
