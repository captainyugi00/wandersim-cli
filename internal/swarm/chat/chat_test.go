package chat

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type ids struct{ n atomic.Int64 }

func (i *ids) NewID() string { return "x" + strconv.FormatInt(i.n.Add(1), 10) }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(0, 0) }

// memStore is an in-memory SessionStore.
type memStore struct{ msgs []domain.Message }

func (s *memStore) Create(context.Context, ports.SessionMeta) error { return nil }
func (s *memStore) Append(_ context.Context, _ domain.SessionID, m ...domain.Message) error {
	s.msgs = append(s.msgs, m...)
	return nil
}

func (s *memStore) Load(context.Context, domain.SessionID) (ports.SessionMeta, []domain.Message, error) {
	return ports.SessionMeta{}, append([]domain.Message(nil), s.msgs...), nil
}

func (s *memStore) List(context.Context) ([]ports.SessionMeta, error)               { return nil, nil }
func (s *memStore) Update(context.Context, domain.SessionID, ports.MetaPatch) error { return nil }

type events struct{ n, usage, started, finished int }

func (e *events) Publish(ev domain.Event) int {
	e.n++
	switch ev.(type) {
	case domain.UsageRecorded:
		e.usage++
	case domain.ToolStarted:
		e.started++
	case domain.ToolFinished:
		e.finished++
	}
	return 1
}

// scripted answers each call with the next script; it records requests.
type scripted struct {
	scripts [][]domain.Chunk
	errs    []error
	reqs    []domain.Request
}

func (p *scripted) Models(context.Context) ([]domain.Model, error) { return nil, nil }
func (p *scripted) Stream(_ context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	i := len(p.reqs)
	p.reqs = append(p.reqs, req)
	return func(yield func(domain.Chunk, error) bool) {
		for _, c := range p.scripts[min(i, len(p.scripts)-1)] {
			if !yield(c, nil) {
				return
			}
		}
		if i < len(p.errs) && p.errs[i] != nil {
			yield(nil, p.errs[i])
		}
	}
}

type echoTools struct{}

func (echoTools) Specs() []domain.ToolSpec { return []domain.ToolSpec{{Name: "read_file"}} }
func (echoTools) Run(_ context.Context, c domain.ToolCall) domain.ToolResult {
	return domain.ToolResult{Content: "ran " + string(c.Name)}
}

var model = domain.Model{ID: "m", Pricing: domain.Pricing{InputPerM: 1_000_000, OutputPerM: 1_000_000}}

func settings() Settings {
	return Settings{Model: model, Effort: domain.EffortHigh, System: "sys", MaxSteps: 4}
}

func newConv(t *testing.T, p ports.Provider, tools Tools) (*Conversation, *memStore, *events) {
	t.Helper()
	store, ev := &memStore{}, &events{}
	deps := session.Deps{Store: store, Meter: meter.New(), Events: ev, Clock: clock{}, IDs: &ids{}}
	s, err := session.Start(context.Background(), config.Defaults(), deps, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &Conversation{Session: s, Provider: p, Agent: "main", Tools: tools, Events: ev, Clock: clock{}, IDs: &ids{}}, store, ev
}

func collect(seq iter.Seq2[domain.Chunk, error]) ([]domain.Chunk, error) {
	var out []domain.Chunk
	for c, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, nil
}

var (
	usage = domain.UsageChunk{Usage: domain.Usage{InputTokens: 3, OutputTokens: 2}}
	call  = domain.ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"a"}`)}
)

func TestPlainTurn(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "hi"}, usage, domain.DoneChunk{}}}}
	c, store, ev := newConv(t, p, nil)
	chunks, err := collect(c.Send(context.Background(), settings(), "hello"))
	if err != nil || len(chunks) != 3 {
		t.Fatalf("%v %v", chunks, err)
	}
	if len(store.msgs) != 2 || store.msgs[0].Text != "hello" || store.msgs[1].Text != "hi" || store.msgs[1].Usage.Total() != 5 {
		t.Fatalf("persisted %+v", store.msgs)
	}
	if req := p.reqs[0]; req.System != "sys" || req.Effort != domain.EffortHigh || len(req.Messages) != 1 {
		t.Fatalf("request %+v", req)
	}
	if ev.n < 3 {
		t.Fatalf("events %d", ev.n)
	}
}

func TestToolRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tools   Tools
		isError bool
		// toolEvents is how many ToolStarted and ToolFinished each.
		toolEvents int
	}{{"runner", echoTools{}, false, 1}, {"no runner", nil, true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			p := &scripted{scripts: [][]domain.Chunk{
				{domain.ToolCallChunk{Call: call}, domain.DoneChunk{Reason: domain.StopToolUse}},
				{domain.TextDelta{Text: "done"}, domain.DoneChunk{}},
			}}
			c, store, ev := newConv(t, p, tc.tools)
			chunks, err := collect(c.Send(context.Background(), settings(), "read a"))
			if ev.started != tc.toolEvents || ev.finished != tc.toolEvents {
				t.Fatalf("tool events: %d started, %d finished", ev.started, ev.finished)
			}
			if err != nil {
				t.Fatal(err)
			}
			var res *domain.ToolResultChunk
			for _, ch := range chunks {
				if r, ok := ch.(domain.ToolResultChunk); ok {
					res = &r
				}
			}
			if res == nil || res.Result.CallID != "c1" || res.Result.IsError != tc.isError {
				t.Fatalf("result chunk %+v", res)
			}
			if len(p.reqs) != 2 || len(p.reqs[1].Messages) != 3 || p.reqs[1].Messages[2].Role != domain.RoleTool {
				t.Fatalf("second request must carry the tool result: %+v", p.reqs)
			}
			if len(store.msgs) != 4 {
				t.Fatalf("persisted %d messages", len(store.msgs))
			}
		})
	}
}

func TestStepLimit(t *testing.T) {
	loop := []domain.Chunk{domain.ToolCallChunk{Call: call}, domain.DoneChunk{Reason: domain.StopToolUse}}
	p := &scripted{scripts: [][]domain.Chunk{loop}}
	c, _, _ := newConv(t, p, echoTools{})
	if _, err := collect(c.Send(context.Background(), settings(), "loop")); !errors.Is(err, ErrStepLimit) {
		t.Fatalf("err = %v", err)
	}
	if len(p.reqs) != settings().MaxSteps {
		t.Fatalf("calls = %d", len(p.reqs))
	}
}

func TestFailureKeepsPartialAnswer(t *testing.T) {
	boom := errors.New("upstream gone")
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "partial"}}}, errs: []error{boom}}
	c, store, _ := newConv(t, p, nil)
	if _, err := collect(c.Send(context.Background(), settings(), "go")); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(store.msgs) != 2 || store.msgs[1].Text != "partial" {
		t.Fatalf("partial answer must persist: %+v", store.msgs)
	}
}

func TestConsumerStopPersistsAndEnds(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "a"}, domain.TextDelta{Text: "b"}, domain.DoneChunk{}}}}
	c, store, _ := newConv(t, p, nil)
	for _, err := range c.Send(context.Background(), settings(), "go") {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if len(store.msgs) != 2 || store.msgs[1].Text != "a" {
		t.Fatalf("persisted %+v", store.msgs)
	}
}

func TestHistoryIsSent(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}}}
	c, _, _ := newConv(t, p, nil)
	for range 2 {
		if _, err := collect(c.Send(context.Background(), settings(), "q")); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(p.reqs[1].Messages); n != 3 {
		t.Fatalf("second turn sees %d messages, want 3", n)
	}
}

func TestClearHidesEarlierTurns(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}}}
	c, store, _ := newConv(t, p, nil)
	if _, err := collect(c.Send(context.Background(), settings(), "before")); err != nil {
		t.Fatal(err)
	}
	if err := c.Mark(context.Background(), settings(), domain.MarkClear, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := collect(c.Send(context.Background(), settings(), "after")); err != nil {
		t.Fatal(err)
	}
	if msgs := p.reqs[len(p.reqs)-1].Messages; len(msgs) != 1 || msgs[0].Text != "after" {
		t.Fatalf("after a clear the model sees only the new turn: %+v", msgs)
	}
	if len(store.msgs) != 5 {
		t.Fatalf("the transcript keeps everything: %d", len(store.msgs))
	}
}

func TestAside(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}}}
	c, store, _ := newConv(t, p, nil)
	if _, err := collect(c.Send(context.Background(), settings(), "before")); err != nil {
		t.Fatal(err)
	}
	if err := c.Mark(context.Background(), settings(), domain.MarkCompact, "old summary"); err != nil {
		t.Fatal(err)
	}
	stored := len(store.msgs)
	out, err := collect(c.Aside(context.Background(), settings(), "summarize"))
	if err != nil || len(out) == 0 {
		t.Fatalf("%v %v", out, err)
	}
	req := p.reqs[len(p.reqs)-1]
	if len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Text != "old summary" || req.Messages[1].Text != "summarize" {
		t.Fatalf("the context after the last boundary, then the instruction, no tools: %+v", req)
	}
	if len(store.msgs) != stored {
		t.Fatal("summarizing stores nothing")
	}
}

func TestAsideIsMetered(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "it is"}, usage, domain.DoneChunk{}}}}
	c, store, ev := newConv(t, p, nil)
	if _, err := collect(c.Aside(context.Background(), settings(), "why?")); err != nil {
		t.Fatal(err)
	}
	if ev.usage != 1 || len(store.msgs) != 0 {
		t.Fatalf("usage metered once (%d), nothing stored (%d)", ev.usage, len(store.msgs))
	}
}

func TestGoalJoinsTheSystemPrompt(t *testing.T) {
	c := &Conversation{Prompts: Prompts{Goal: "goal: %s"}}
	tests := []struct {
		system, goal, want string
	}{
		{"", "", ""},
		{"be terse", "", "be terse"},
		{"", "ship it", "goal: ship it"},
		{"be terse", "ship it", "be terse\n\ngoal: ship it"},
	}
	for _, tt := range tests {
		if got := c.system(Settings{System: tt.system, Goal: tt.goal}); got != tt.want {
			t.Errorf("%q + %q = %q, want %q", tt.system, tt.goal, got, tt.want)
		}
	}
}

func TestManualFollowsTheUsersPrompt(t *testing.T) {
	c := &Conversation{Prompts: Prompts{Goal: "goal: %s"}}
	tests := []struct {
		prompt, goal, want string
	}{
		{"", "", "manual"},
		{"  my prompt\n", "", "  my prompt\n\n\nmanual"},
		{"mine", "ship it", "mine\n\nmanual\n\ngoal: ship it"},
	}
	for _, tt := range tests {
		if got := c.system(Settings{Prompt: tt.prompt, System: "manual", Goal: tt.goal}); got != tt.want {
			t.Errorf("%q + %q = %q, want %q", tt.prompt, tt.goal, got, tt.want)
		}
	}
}

// TestUserPromptAddsToTheDefault layers the system prompt: the built-in
// prompt first, the user's after it (never instead of it), then the
// manual, the environment and the goal.
func TestUserPromptAddsToTheDefault(t *testing.T) {
	c := &Conversation{Prompts: Prompts{Default: "built-in", Goal: "goal: %s"}}
	tests := []struct {
		name string
		s    Settings
		want string
	}{
		{"default alone", Settings{}, "built-in"},
		{"user prompt after it", Settings{Prompt: "mine"}, "built-in\n\nmine"},
		{
			"every part",
			Settings{Prompt: "mine", System: "manual", Env: "env", Goal: "ship it"},
			"built-in\n\nmine\n\nmanual\n\nenv\n\ngoal: ship it",
		},
		{"no user prompt", Settings{System: "manual", Env: "env"}, "built-in\n\nmanual\n\nenv"},
	}
	for _, tt := range tests {
		if got := c.system(tt.s); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestEnvironmentIsReadOncePerTurn fills the environment when a turn
// starts, for the model the turn runs, and keeps it for every step.
func TestEnvironmentIsReadOncePerTurn(t *testing.T) {
	c := &Conversation{}
	if got := c.current(context.Background(), Settings{Env: "kept"}); got.Env != "kept" {
		t.Fatalf("without Env the settings are unchanged: %q", got.Env)
	}
	calls := 0
	c.Env = func(_ context.Context, m domain.ModelID) string {
		calls++
		return "env for " + string(m)
	}
	got := c.current(context.Background(), Settings{Model: domain.Model{ID: "glm"}})
	if got.Env != "env for glm" || calls != 1 {
		t.Fatalf("%q after %d calls", got.Env, calls)
	}
}

func TestBuiltinPrompts(t *testing.T) {
	p, err := LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if p.Default == "" || strings.HasSuffix(p.Default, "\n") {
		t.Fatalf("the default prompt is read and trimmed: %q", p.Default)
	}
}

// showingTools shows two chunks while it runs, recording what Show
// answered.
type showingTools struct{ answers []bool }

func (*showingTools) Specs() []domain.ToolSpec { return []domain.ToolSpec{{Name: "read_file"}} }
func (s *showingTools) Run(ctx context.Context, c domain.ToolCall) domain.ToolResult {
	show := Show(ctx)
	for _, text := range []string{"one", "two"} {
		s.answers = append(s.answers, show(domain.SwarmProgress{Label: text}))
	}
	return domain.ToolResult{CallID: c.ID, Content: "shown"}
}

// TestToolsShowIntoTheTurn: what a running tool shows streams into the
// turn before its result; once the consumer stops, Show says so and the
// turn ends with nothing more yielded, the result still persisted.
func TestToolsShowIntoTheTurn(t *testing.T) {
	script := [][]domain.Chunk{
		{domain.ToolCallChunk{Call: call}, domain.DoneChunk{Reason: domain.StopToolUse}},
		{domain.TextDelta{Text: "done"}, domain.DoneChunk{}},
	}
	tools := &showingTools{}
	c, _, _ := newConv(t, &scripted{scripts: script}, tools)
	chunks, err := collect(c.Send(context.Background(), settings(), "go"))
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, ch := range chunks {
		switch ch := ch.(type) {
		case domain.SwarmProgress:
			order = append(order, ch.Label)
		case domain.ToolResultChunk:
			order = append(order, ch.Result.Content)
		}
	}
	if len(order) != 3 || order[0] != "one" || order[1] != "two" || order[2] != "shown" {
		t.Fatalf("turn order %v", order)
	}

	tools = &showingTools{}
	c, store, _ := newConv(t, &scripted{scripts: script}, tools)
	for ch, err := range c.Send(context.Background(), settings(), "go") {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ch.(domain.SwarmProgress); ok {
			break
		}
	}
	if len(tools.answers) != 2 || tools.answers[0] || tools.answers[1] {
		t.Fatalf("show answered %v, want the consumer's stop", tools.answers)
	}
	if last := store.msgs[len(store.msgs)-1]; last.ToolResult == nil || last.ToolResult.Content != "shown" {
		t.Fatalf("the tool result must persist: %+v", store.msgs)
	}
	if !Show(context.Background())(domain.TextDelta{}) {
		t.Fatal("outside a turn Show shows nothing and goes on")
	}
}
