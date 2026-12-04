package commands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// crew is a fake AgentsHost over a real roster.
type crew struct {
	*roster.Roster
	posted []string
	refuse error
}

func (c *crew) Post(to domain.AgentID, text string) error {
	if c.refuse != nil {
		return c.refuse
	}
	c.posted = append(c.posted, string(to)+": "+text)
	return nil
}

func (c *crew) Diff(id domain.AgentID) (domain.DiffStat, bool) {
	if id == "run/impl" {
		return domain.DiffStat{Added: 12, Deleted: 3}, true
	}
	return domain.DiffStat{}, false
}

func newCrew(t *testing.T) *crew {
	t.Helper()
	r := roster.New(roster.Options{History: 4096, MaxAgents: 16, PreviewRunes: 40})
	t.Cleanup(r.Close)
	meta := func(agent domain.AgentID) domain.Meta {
		return domain.Meta{At: time.Unix(10, 0), Session: "s1", Agent: agent}
	}
	impl, test := domain.AgentID("run/impl"), domain.AgentID("run/test")
	for _, e := range []domain.Event{
		domain.PlanReady{Layers: []domain.LayerProgress{
			{Layer: "layer-1", Steps: []domain.StepProgress{{Step: "impl", Agent: impl, Category: "implement", Brief: "fix the parser"}}},
			{Layer: "layer-2", Steps: []domain.StepProgress{{Step: "test", Agent: test, Category: "test", Brief: "cover it"}}},
		}},
		domain.AgentStatusChanged{Meta: meta(impl), Status: domain.AgentWorking, Note: "fix the parser"},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.ThinkingDelta{Text: "the lexer drops "}},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.ThinkingDelta{Text: "the last token"}},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.ToolCallChunk{Call: domain.ToolCall{
			Name: "read_file", Args: []byte(`{"path":"lexer.go"}`),
		}}},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.ToolResultChunk{Result: domain.ToolResult{Content: "1 package lexer\n2 ..."}}},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.TextDelta{Text: "Found it: "}},
		domain.AgentStreamed{Meta: meta(impl), Chunk: domain.TextDelta{Text: "the loop stops one short."}},
		domain.MailDelivered{Meta: meta(impl), From: domain.You, Text: "keep the API as it is"},
		domain.AgentSaid{Meta: meta(impl), To: test, Text: "parser fixed, over to you"},
		domain.AgentLivenessChanged{Meta: meta(test), Liveness: domain.Stale},
	} {
		r.Apply(e)
	}
	return &crew{Roster: r}
}

func agentsSet(t *testing.T, h AgentsHost) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, AgentsName), Agents(h, AgentsLayout{Rows: 12, FocusRows: 12, OutputRows: 5}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAgentsListAndFocus(t *testing.T) {
	h := newCrew(t)
	v := mustRun(t, agentsSet(t, h), "/agents").(Open).View
	for _, ok := range []bool{is[Ticker](v), is[Animator](v), is[Waker](v), is[Closer](v), is[Sizer](v)} {
		if !ok {
			t.Fatal("the agents panel is a live, still, waking, closable, sized view")
		}
	}
	golden.Assert(t, "agents_list", render(t, v))

	ctx := context.Background()
	v.Nav(ctx, NavSelect)
	golden.Assert(t, "agents_focus", render(t, v))

	// Enter on an empty input shows thinking.
	v.Nav(ctx, NavSelect)
	if out := render(t, v); !strings.Contains(out, "the lexer drops the last token") {
		t.Fatalf("thinking hidden:\n%s", out)
	}

	// Typing writes to the agent.
	v.Type("use tabs")
	v.Nav(ctx, NavErase)
	v.Type("s!")
	if out := render(t, v); !strings.Contains(out, "use tabs!") {
		t.Fatalf("input not shown:\n%s", out)
	}
	v.Nav(ctx, NavSelect)
	if len(h.posted) != 1 || h.posted[0] != "run/impl: use tabs!" {
		t.Fatalf("posted %v", h.posted)
	}
	if out := render(t, v); !strings.Contains(out, "sent") {
		t.Fatalf("no confirmation:\n%s", out)
	}

	// esc goes back to the list, then closes.
	if _, done := v.Nav(ctx, NavCancel); done {
		t.Fatal("esc in focus goes back to the list")
	}
	if _, done := v.Nav(ctx, NavCancel); !done {
		t.Fatal("esc in the list closes")
	}
	if v.(Waker).Wait(ctx) {
		t.Fatal("a closed panel does not wake")
	}
}

func TestAgentsFollowTheRosterLive(t *testing.T) {
	h := newCrew(t)
	v := mustRun(t, agentsSet(t, h), "/agents run/impl").(Open).View
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// Drain the news of the setup, then add more.
	for len(h.Changed()) > 0 {
		<-h.Changed()
	}
	h.Apply(domain.AgentStreamed{Meta: domain.Meta{Agent: "run/impl"}, Chunk: domain.TextDelta{Text: " Patched."}})
	if !v.(Waker).Wait(ctx) {
		t.Fatal("news must wake the panel")
	}
	v.(Ticker).Tick(time.Now())
	if out := render(t, v); !strings.Contains(out, "Patched.") {
		t.Fatalf("new text not shown:\n%s", out)
	}
	if v.(Animator).Animating() {
		t.Fatal("the panel never animates")
	}
	// Opened on an agent, esc closes at once.
	if _, done := v.Nav(ctx, NavCancel); !done {
		t.Fatal("esc closes a panel opened on an agent")
	}
}

func TestAgentsFilterAndScroll(t *testing.T) {
	h := newCrew(t)
	v := mustRun(t, agentsSet(t, h), "/agents").(Open).View
	v.Type("test")
	if out := render(t, v); strings.Contains(out, "run/impl") || !strings.Contains(out, "run/test") {
		t.Fatalf("filter:\n%s", out)
	}
	v.Nav(context.Background(), NavErase)
	v.Type("zzz")
	if out := render(t, v); !strings.Contains(out, "no agents") {
		t.Fatalf("empty filter:\n%s", out)
	}
	for range len("teszzz") {
		v.Nav(context.Background(), NavErase)
	}
	v.Nav(context.Background(), NavSelect)
	v.(Sizer).Resize(72, 6)
	tail := render(t, v)
	for range 50 {
		v.Nav(context.Background(), NavUp)
	}
	top := render(t, v)
	if tail == top || !strings.Contains(top, "working") {
		t.Fatalf("scrolling up shows the start:\n%s", top)
	}
	for range 50 {
		v.Nav(context.Background(), NavDown)
	}
	if render(t, v) != tail {
		t.Fatal("scrolling down returns to the tail")
	}
}

func TestAgentsDirectMessageAndErrors(t *testing.T) {
	h := newCrew(t)
	s := agentsSet(t, h)
	if n, ok := mustRun(t, s, "/agents run/test please add a fuzz test").(Notice); !ok || !strings.Contains(n.Text, "run/test") {
		t.Fatalf("direct message: %#v", n)
	}
	if len(h.posted) != 1 || h.posted[0] != "run/test: please add a fuzz test" {
		t.Fatalf("posted %v", h.posted)
	}
	if n, ok := mustRun(t, s, "/agents nobody").(Notice); !ok || !strings.Contains(n.Text, "nobody") {
		t.Fatalf("unknown agent: %#v", n)
	}
	h.refuse = errors.New("mailbox: full")
	if n, ok := mustRun(t, s, "/agents run/test hi").(Notice); !ok || !strings.Contains(n.Text, "full") {
		t.Fatalf("refused: %#v", n)
	}
	v := mustRun(t, s, "/agents run/test").(Open).View
	v.Type("hi")
	v.Nav(context.Background(), NavSelect)
	if out := render(t, v); !strings.Contains(out, "not sent") {
		t.Fatalf("refusal not shown:\n%s", out)
	}
}

func TestFocusRunsAgents(t *testing.T) {
	h := newCrew(t)
	s := agentsSet(t, h)
	if _, ok := Focus(context.Background(), s, "run/impl").(Open); !ok {
		t.Fatal("focus opens the panel")
	}
	if _, ok := Focus(context.Background(), s, "nobody").(Notice); !ok {
		t.Fatal("focus on an unknown agent is a notice")
	}
}

// testWorking is working-line copy in the shape of text.json's.
var testWorking = WorkingLine{
	Text: kit.WorkingText{
		Verbs: []string{"Scouting"}, Detail: "(%s)", In: "%s %s in", Cached: "(%s cached)", Out: "%s %s out",
		Thinking: "%s %s thinking", StateThinking: "thinking with %s effort", StateWriting: "writing",
		StateRunning: "running %s", StateRunningMany: "running %d tools",
	},
	Motion: kit.WorkingMotion{Glyph: 120 * time.Millisecond, Shimmer: 110 * time.Millisecond, Band: 3, Animate: true},
	Effort: func() domain.Effort { return domain.EffortHigh },
}

func TestAgentsFocusShowsTheWorkingLine(t *testing.T) {
	h := newCrew(t)
	h.Apply(domain.UsageRecorded{
		Meta:  domain.Meta{At: time.Unix(11, 0), Agent: "run/impl"},
		Usage: domain.Usage{InputTokens: 18_400, CachedInputTokens: 12_100, OutputTokens: 1_234, ThinkingTokens: 340},
	})
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, AgentsName), Agents(h, AgentsLayout{Rows: 12, FocusRows: 12, OutputRows: 5, Working: testWorking}))
	if err != nil {
		t.Fatal(err)
	}
	v := mustRun(t, s, "/agents").(Open).View
	if v.(Animator).Animating() {
		t.Fatal("the list has no working line to animate")
	}
	v.Nav(context.Background(), NavSelect)
	v.(Ticker).Tick(time.Unix(22, 0))
	if !v.(Animator).Animating() {
		t.Fatal("a working agent's line animates")
	}
	golden.Assert(t, "agents_focus_working", render(t, v))

	// The agent runs a tool, then finishes: the line follows, then goes.
	meta := domain.Meta{At: time.Unix(23, 0), Agent: "run/impl"}
	h.Apply(domain.AgentStreamed{Meta: meta, Chunk: domain.ToolCallChunk{Call: domain.ToolCall{Name: "shell"}}})
	v.(Ticker).Tick(time.Unix(24, 0))
	if out := render(t, v); !strings.Contains(out, "running shell") {
		t.Fatalf("no running state:\n%s", out)
	}
	h.Apply(domain.AgentStatusChanged{Meta: meta, Status: domain.AgentDone})
	v.(Ticker).Tick(time.Unix(25, 0))
	if out := render(t, v); strings.Contains(out, "Scouting") || v.(Animator).Animating() {
		t.Fatalf("a finished agent keeps its working line:\n%s", out)
	}
}
