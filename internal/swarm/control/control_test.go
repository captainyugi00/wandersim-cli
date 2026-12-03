package control

import (
	"context"
	"errors"
	"iter"
	"testing"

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

// echo records the settings each turn saw and the marks appended.
type echo struct {
	seen  []chat.Settings
	marks []domain.Mark
}

func (e *echo) Footprint(context.Context, chat.Settings) (domain.Footprint, error) {
	return domain.Footprint{Messages: 1}, nil
}

func (e *echo) Mark(_ context.Context, _ chat.Settings, m domain.Mark, _ string) error {
	e.marks = append(e.marks, m)
	return nil
}

func (e *echo) Send(_ context.Context, s chat.Settings, _ string) iter.Seq2[domain.Chunk, error] {
	e.seen = append(e.seen, s)
	return func(yield func(domain.Chunk, error) bool) {
		yield(domain.UsageChunk{Usage: domain.Usage{InputTokens: 250}}, nil)
	}
}

var models = []domain.Model{{ID: "a", ContextTokens: 1000}, {ID: "b", ContextTokens: 500}}

func TestSettingsReachTurnsAndPersist(t *testing.T) {
	conv, sl, st := &echo{}, &slots{}, &store{}
	c := New(conv, sl, st, models, chat.Settings{Model: models[0], Effort: domain.EffortMedium})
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
	c := New(&echo{}, &slots{}, st, models, chat.Settings{Model: models[0]})
	if err := c.Rename(context.Background(), "auth refactor"); err != nil {
		t.Fatal(err)
	}
	if c.Name() != "auth refactor" || len(st.patches) != 1 || *st.patches[0].Name != "auth refactor" {
		t.Fatalf("name %q patches %+v", c.Name(), st.patches)
	}
}

func TestClear(t *testing.T) {
	conv := &echo{}
	c := New(conv, &slots{}, &store{}, models, chat.Settings{Model: models[0]})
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
