package control

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type slots struct{ held, max int }

func (s *slots) Acquire(context.Context, governor.Class, int64) (governor.Release, error) {
	s.held++
	s.max = max(s.max, s.held)
	return func() { s.held-- }, nil
}

type store struct{ patches []ports.MetaPatch }

func (s *store) Update(_ context.Context, p ports.MetaPatch) error {
	s.patches = append(s.patches, p)
	return nil
}

// echo records the settings each turn saw, the marks appended and the
// summaries asked for. Its context shrinks to the summary once compacted.
type echo struct {
	seen         []chat.Settings
	marks        []domain.Mark
	stored       []string
	instructions []string
	// summary is what Summarize streams, in two deltas.
	summary string
	// input is what each turn reports as its input tokens.
	input int64
	// history is the stored transcript; rewinds are appended to it.
	history []domain.Message
	// spent is the usage metered through Spend.
	spent []spend
}

func (e *echo) Transcript(context.Context) ([]domain.Message, error) { return e.history, nil }

func (e *echo) Spend(s chat.Settings, u domain.Usage) {
	e.spent = append(e.spent, spend{model: s.Model.ID, usage: u})
}

type spend struct {
	model domain.ModelID
	usage domain.Usage
}

func (e *echo) Rewind(_ context.Context, _ chat.Settings, to domain.MessageID) error {
	e.history = append(e.history, domain.Message{Role: domain.RoleSystem, Mark: domain.MarkRewind, Target: to})
	return nil
}

func (e *echo) Footprint(context.Context, chat.Settings) (domain.Footprint, error) {
	if len(e.stored) > 0 {
		return domain.Footprint{Messages: int64(len(e.stored[len(e.stored)-1]))}, nil
	}
	return domain.Footprint{Messages: 900}, nil
}

func (e *echo) Mark(_ context.Context, _ chat.Settings, m domain.Mark, summary string) error {
	e.marks = append(e.marks, m)
	if m == domain.MarkCompact {
		e.stored = append(e.stored, summary)
	}
	return nil
}

func (e *echo) Aside(_ context.Context, _ chat.Settings, instruction string) iter.Seq2[domain.Chunk, error] {
	e.instructions = append(e.instructions, instruction)
	return func(yield func(domain.Chunk, error) bool) {
		half := len(e.summary) / 2
		if yield(domain.TextDelta{Text: e.summary[:half]}, nil) {
			yield(domain.TextDelta{Text: e.summary[half:]}, nil)
		}
	}
}

func (e *echo) Send(_ context.Context, s chat.Settings, _ string) iter.Seq2[domain.Chunk, error] {
	e.seen = append(e.seen, s)
	return func(yield func(domain.Chunk, error) bool) {
		yield(domain.UsageChunk{Usage: domain.Usage{InputTokens: cmp.Or(e.input, 250)}}, nil)
	}
}

func (e *echo) Wake(ctx context.Context, s chat.Settings) iter.Seq2[domain.Chunk, error] {
	return e.Send(ctx, s, "")
}

var models = []domain.Model{{ID: "a", ContextTokens: 1000}, {ID: "b", ContextTokens: 500}}

func TestSettingsReachTurnsAndPersist(t *testing.T) {
	conv, sl, st := &echo{}, &slots{}, &store{}
	c := New(Binding{Conv: conv, Store: st}, sl, models, chat.Settings{Model: models[0], Effort: domain.EffortMedium}, Options{})
	drain := func() {
		for _, err := range c.Send(context.Background(), "x") {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	drain()
	if c.ContextUsed() != 0.25 {
		t.Fatalf("context %v", c.ContextUsed())
	}
	if _, err := c.SetModel(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	if c.ContextUsed() != 0 {
		t.Fatal("a new model starts with an unknown context fill")
	}
	if err := c.SetEffort(context.Background(), domain.EffortHigh); err != nil {
		t.Fatal(err)
	}
	drain()
	last := conv.seen[len(conv.seen)-1]
	if last.Model.ID != "b" || last.Effort != domain.EffortHigh {
		t.Fatalf("turn saw %+v", last)
	}
	if len(st.patches) != 2 || *st.patches[0].Model != "b" || *st.patches[1].Effort != domain.EffortHigh {
		t.Fatalf("patches %+v", st.patches)
	}
	if sl.held != 0 || sl.max != 1 {
		t.Fatalf("slots held %d max %d", sl.held, sl.max)
	}
	if _, err := c.SetModel(context.Background(), "zzz"); !errors.Is(err, ErrUnknownModel) {
		t.Fatal(err)
	}
}

func TestRename(t *testing.T) {
	st := &store{}
	c := New(Binding{Conv: &echo{}, Store: st}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	if err := c.Rename(context.Background(), "auth refactor"); err != nil {
		t.Fatal(err)
	}
	if c.Name() != "auth refactor" || len(st.patches) != 1 || *st.patches[0].Name != "auth refactor" {
		t.Fatalf("name %q patches %+v", c.Name(), st.patches)
	}
}

func TestSetSystem(t *testing.T) {
	st := &store{}
	c := New(Binding{Conv: &echo{}, Store: st}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	c.SetSystem("manual")
	if c.Settings().System != "manual" || len(st.patches) != 0 {
		t.Fatalf("system %q patches %+v", c.Settings().System, st.patches)
	}
}

func TestClear(t *testing.T) {
	conv := &echo{}
	c := New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	for _, err := range c.Send(context.Background(), "x") {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(conv.marks) != 1 || conv.marks[0] != domain.MarkClear || c.ContextUsed() != 0 {
		t.Fatalf("marks %v context %v", conv.marks, c.ContextUsed())
	}
}

func compactCtl(conv *echo, auto float64) *Controller {
	return New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{AutoCompactAt: auto, CompactPrompt: "summarize", BtwPrompt: "aside"})
}

func drain(t *testing.T, seq iter.Seq2[domain.Chunk, error]) ([]domain.Chunk, error) {
	t.Helper()
	var out []domain.Chunk
	for ch, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, ch)
	}
	return out, nil
}

func TestCompact(t *testing.T) {
	conv := &echo{summary: "goals and files"}
	c := compactCtl(conv, 0)
	out, err := drain(t, c.Compact(context.Background(), "keep the auth plan"))
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.stored) != 1 || conv.stored[0] != "goals and files" {
		t.Fatalf("the whole summary is stored: %q", conv.stored)
	}
	if conv.instructions[0] != "summarize\n\nkeep the auth plan" {
		t.Fatalf("focus follows the prompt: %q", conv.instructions[0])
	}
	done, ok := out[len(out)-1].(domain.Compacted)
	if !ok || done.Before != 900 || done.After != 15 || done.Auto {
		t.Fatalf("ends with the result: %+v", out)
	}
	if c.ContextUsed() != 15.0/1000 {
		t.Fatalf("context fill follows the summary: %v", c.ContextUsed())
	}
}

func TestEmptySummaryKeepsContext(t *testing.T) {
	conv := &echo{summary: "  "}
	if _, err := drain(t, compactCtl(conv, 0).Compact(context.Background(), "")); !errors.Is(err, ErrEmptySummary) {
		t.Fatalf("err %v", err)
	}
	if len(conv.marks) != 0 {
		t.Fatal("nothing is marked")
	}
}

func TestAutoCompact(t *testing.T) {
	tests := []struct {
		name  string
		input int64
		auto  float64
		want  bool
	}{
		{"below the threshold", 500, 0.85, false},
		{"at the threshold", 850, 0.85, true},
		{"off", 990, 0, false},
	}
	for _, tt := range tests {
		conv := &echo{summary: "notes", input: tt.input}
		out, err := drain(t, compactCtl(conv, tt.auto).Send(context.Background(), "x"))
		if err != nil {
			t.Fatal(err)
		}
		last, compacted := out[len(out)-1].(domain.Compacted)
		if compacted != tt.want || (compacted && !last.Auto) {
			t.Errorf("%s: %+v", tt.name, out)
		}
	}
}

func TestSystemPromptFollowsTheModel(t *testing.T) {
	prompts := map[domain.ModelID]string{"a": "prompt a"}
	conv := &echo{}
	open := func(_ context.Context, id domain.SessionID) (Binding, ports.SessionMeta, []domain.Message, error) {
		return Binding{ID: id, Conv: conv, Store: &store{}}, ports.SessionMeta{ID: id, Model: "a"}, nil, nil
	}
	c := New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{
		Open: open, Prompt: func(m domain.ModelID) string { return prompts[m] },
	})
	c.SetSystem("manual")
	if s := c.Settings(); s.Prompt != "prompt a" || s.System != "manual" {
		t.Fatal("the starting model's prompt, next to the manual")
	}
	if _, err := c.SetModel(context.Background(), "b"); err != nil || c.Settings().Prompt != "" {
		t.Fatalf("model b has none: %v", err)
	}
	prompts["b"] = "prompt b"
	if _, err := drain(t, c.Send(context.Background(), "x")); err != nil || conv.seen[0].Prompt != "prompt b" {
		t.Fatalf("a newly assigned prompt reaches the next turn: %v %+v", err, conv.seen)
	}
	if _, err := c.Resume(context.Background(), "s2"); err != nil || c.Settings().Prompt != "prompt a" {
		t.Fatalf("resume brings the session's model and its prompt: %v", err)
	}
}

func TestResume(t *testing.T) {
	high := domain.EffortHigh
	closed := 0
	stored := []domain.Message{{Role: domain.RoleUser, Text: "earlier"}}
	next := &echo{}
	open := func(_ context.Context, id domain.SessionID) (Binding, ports.SessionMeta, []domain.Message, error) {
		if id != "s2" {
			return Binding{}, ports.SessionMeta{}, nil, errors.New("no such session")
		}
		meta := ports.SessionMeta{ID: id, Name: "auth refactor", Model: "b", Effort: &high, Goal: "ship auth"}
		return Binding{ID: id, Conv: next, Store: &store{}, Close: func() { closed += 10 }}, meta, stored, nil
	}
	c := New(Binding{ID: "s1", Conv: &echo{}, Store: &store{}, Close: func() { closed++ }}, &slots{}, models,
		chat.Settings{Model: models[0], Effort: domain.EffortLow}, Options{Open: open})

	if _, err := c.Resume(context.Background(), "nope"); err == nil || c.ID() != "s1" || closed != 0 {
		t.Fatal("a failed resume keeps the current session")
	}
	msgs, err := c.Resume(context.Background(), "s2")
	if err != nil || len(msgs) != 1 || msgs[0].Text != "earlier" {
		t.Fatalf("%v %v", msgs, err)
	}
	s := c.Settings()
	if c.ID() != "s2" || c.Name() != "auth refactor" || c.Goal() != "ship auth" || s.Model.ID != "b" || s.Effort != domain.EffortHigh || closed != 1 {
		t.Fatalf("id %s name %q settings %+v closed %d", c.ID(), c.Name(), s, closed)
	}
	if c.ContextUsed() != 900.0/500 {
		t.Fatalf("context fill comes from the resumed transcript: %v", c.ContextUsed())
	}
	if _, err := drain(t, c.Send(context.Background(), "hi")); err != nil {
		t.Fatal(err)
	}
	if len(next.seen) != 1 {
		t.Fatal("turns go to the resumed session")
	}
	c.Close()
	if closed != 11 {
		t.Fatalf("Close closes the resumed session: %d", closed)
	}
}

func TestResumeRefusedMidTurn(t *testing.T) {
	c := New(Binding{ID: "s1", Conv: &echo{}, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	next, stop := iter.Pull2(c.Send(context.Background(), "x"))
	defer stop()
	if _, err, _ := next(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Resume(context.Background(), "s2"); !errors.Is(err, ErrBusy) {
		t.Fatalf("err %v", err)
	}
}

func TestBtw(t *testing.T) {
	conv := &echo{summary: "because"}
	out, err := drain(t, compactCtl(conv, 0).Btw(context.Background(), "why retries?"))
	if err != nil || len(out) != 2 {
		t.Fatalf("%v %v", out, err)
	}
	if conv.instructions[0] != "aside\n\nwhy retries?" || len(conv.marks) != 0 {
		t.Fatalf("framed %q, marks %v", conv.instructions[0], conv.marks)
	}
}

func TestSpendChargesTheCurrentModel(t *testing.T) {
	conv := &echo{}
	c := New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	if _, err := c.SetModel(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	c.Spend(domain.Usage{InputTokens: 7})
	if len(conv.spent) != 1 || conv.spent[0].model != "b" || conv.spent[0].usage.InputTokens != 7 {
		t.Fatalf("spent %+v", conv.spent)
	}
}

func TestGoal(t *testing.T) {
	st := &store{}
	c := New(Binding{Conv: &echo{}, Store: st}, &slots{}, models, chat.Settings{Model: models[0]}, Options{})
	if err := c.SetGoal(context.Background(), "ship it"); err != nil {
		t.Fatal(err)
	}
	if c.Goal() != "ship it" || c.Settings().Goal != "ship it" || *st.patches[0].Goal != "ship it" {
		t.Fatalf("goal %q patches %+v", c.Goal(), st.patches)
	}
}

func TestRewind(t *testing.T) {
	at := func(sec int64) time.Time { return time.Unix(sec, 0) }
	conv := &echo{history: []domain.Message{
		{ID: "u1", Role: domain.RoleUser, Text: "first", At: at(10)},
		{ID: "a1", Role: domain.RoleAssistant, Text: "done", At: at(11)},
		{ID: "u2", Role: domain.RoleUser, Text: "second", At: at(20)},
		{ID: "a2", Role: domain.RoleAssistant, Text: "done too", At: at(21)},
	}}
	var since []time.Time
	restore := func(_ context.Context, t time.Time) ([]string, error) {
		since = append(since, t)
		return []string{"main.go"}, nil
	}
	c := New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{Restore: restore})
	turns, err := c.Turns(context.Background())
	if err != nil || len(turns) != 2 || turns[1].ID != "u2" {
		t.Fatalf("prompts are the rewind points: %+v %v", turns, err)
	}
	ctxNow, files, err := c.Rewind(context.Background(), "u2")
	if err != nil {
		t.Fatal(err)
	}
	if len(since) != 1 || !since[0].Equal(at(20)) || len(files) != 1 {
		t.Fatalf("files changed since the prompt are restored: %v %v", since, files)
	}
	if len(ctxNow) != 2 || ctxNow[1].ID != "a1" {
		t.Fatalf("the context ends before the prompt: %+v", ctxNow)
	}
	if _, _, err := c.Rewind(context.Background(), "u2"); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("a prompt already rewound past is gone: %v", err)
	}
}

func TestRewindKeepsConversationWhenRestoreFails(t *testing.T) {
	conv := &echo{history: []domain.Message{{ID: "u1", Role: domain.RoleUser, Text: "first"}}}
	restore := func(context.Context, time.Time) ([]string, error) { return nil, errors.New("disk full") }
	c := New(Binding{Conv: conv, Store: &store{}}, &slots{}, models, chat.Settings{Model: models[0]}, Options{Restore: restore})
	if _, _, err := c.Rewind(context.Background(), "u1"); err == nil || len(conv.history) != 1 {
		t.Fatalf("no boundary without the files: %v %d", err, len(conv.history))
	}
}
