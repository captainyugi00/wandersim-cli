package plan

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// fakeModel answers each call with the next of its replies, streamed as
// thinking, text and usage; it records the requests.
type fakeModel struct {
	replies []string
	reqs    []domain.Request
	err     error
}

func (f *fakeModel) Stream(_ context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		f.reqs = append(f.reqs, req)
		if f.err != nil {
			yield(nil, f.err)
			return
		}
		reply := f.replies[min(len(f.reqs), len(f.replies))-1]
		for _, c := range []domain.Chunk{
			domain.ThinkingDelta{Text: "slicing"},
			domain.TextDelta{Text: reply},
			domain.UsageChunk{Usage: domain.Usage{InputTokens: 10, OutputTokens: 5}},
			domain.DoneChunk{Reason: domain.StopEnd},
		} {
			if !yield(c, nil) {
				return
			}
		}
	}
}

const (
	goodTwo = `{"layers":[{"steps":[{"id":"survey","category":"explore","brief":"read the parser"}]},` +
		`{"steps":[{"id":"edit","category":"implement","brief":"fix the parser","deps":["survey"],"scope":["parser/**"]}]}]}`
	goodThree = `{"layers":[{"steps":[{"id":"survey","category":"explore","brief":"read"}]},` +
		`{"steps":[{"id":"edit","category":"implement","brief":"fix","deps":["survey"]},` +
		`{"id":"cover","category":"test","brief":"test","deps":["survey"]}]}]}`
)

func newTestModel(t *testing.T, f *fakeModel, limits Limits) (*Model, *domain.Usage) {
	t.Helper()
	prompts, err := LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	var spent domain.Usage
	if limits.Attempts == 0 {
		limits.Attempts = 3
	}
	m, err := NewModel(ModelOptions{
		Provider: f, Prompts: prompts, Limits: limits,
		Call:  func() Call { return Call{Model: "m", Effort: domain.EffortLow} },
		Spend: func(u domain.Usage) { spent = spent.Add(u) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, &spent
}

func TestModelPlansFromJSON(t *testing.T) {
	for name, reply := range map[string]string{
		"bare":   goodTwo,
		"fenced": "Here is the plan:\n```json\n" + goodTwo + "\n```\nGood luck {really}.",
		"prose":  "I thought about {this} first.\n" + goodTwo,
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeModel{replies: []string{reply}}
			m, spent := newTestModel(t, f, Limits{Proposed: 8, MaxSteps: 24})
			var shown []domain.Chunk
			p, err := m.Plan(context.Background(), Request{Task: "fix the parser", Observe: func(c domain.Chunk) bool {
				shown = append(shown, c)
				return true
			}})
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(p); len(got) != 2 || got[0][0] != "survey" || got[1][0] != "edit" {
				t.Fatalf("layers = %v", got)
			}
			if p.Task != "fix the parser" || p.Layers[1].ID != LayerID(1) || p.Layers[1].Steps[0].Scope[0] != "parser/**" {
				t.Fatalf("plan = %+v", p)
			}
			if len(f.reqs) != 1 || spent.Total() != 15 {
				t.Fatalf("calls %d, spent %+v", len(f.reqs), *spent)
			}
			if len(shown) != 1 || shown[0] != (domain.ThinkingDelta{Text: "slicing"}) {
				t.Fatalf("shown %v, want the thinking only", shown)
			}
			req := f.reqs[0]
			if req.Model != "m" || req.Effort != domain.EffortLow || len(req.Tools) != 0 {
				t.Fatalf("request %+v", req)
			}
			for _, want := range []string{"explore, design, implement, test, verify, document"} {
				if !strings.Contains(req.System, want) {
					t.Fatalf("system prompt lacks %q", want)
				}
			}
			ask := req.Messages[0].Text
			for _, want := range []string{"fix the parser", "between 1 and 8", "at most 24 model calls"} {
				if !strings.Contains(ask, want) {
					t.Fatalf("ask %q lacks %q", ask, want)
				}
			}
		})
	}
}

func TestModelRetriesWithTheReason(t *testing.T) {
	f := &fakeModel{replies: []string{`{"layers":[{"steps":[{"id":"a","category":"nonsense","brief":"x"}]}]}`, goodTwo}}
	m, spent := newTestModel(t, f, Limits{Proposed: 8})
	p, err := m.Plan(context.Background(), Request{Task: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Steps() != 2 || len(f.reqs) != 2 || spent.Total() != 30 {
		t.Fatalf("steps %d calls %d spent %+v", p.Steps(), len(f.reqs), *spent)
	}
	retry := f.reqs[1].Messages
	if len(retry) != 3 || retry[1].Role != domain.RoleAssistant || retry[2].Role != domain.RoleUser ||
		!strings.Contains(retry[2].Text, "rejected") || !strings.Contains(retry[2].Text, "category") {
		t.Fatalf("retry conversation %+v", retry)
	}
}

func TestModelFailsAfterAttempts(t *testing.T) {
	for name, reply := range map[string]string{
		"garbage":     "I cannot plan this.",
		"broken json": `{"layers": [`,
		"no layers":   `{"steps": []}`,
		"cycle":       `{"layers":[{"steps":[{"id":"a","category":"explore","brief":"x","deps":["a"]}]}]}`,
		"bad id":      `{"layers":[{"steps":[{"id":"A/b","category":"explore","brief":"x"}]}]}`,
		"empty layer": `{"layers":[{"steps":[{"id":"a","category":"explore","brief":"x"}]},{"steps":[]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeModel{replies: []string{reply}}
			m, _ := newTestModel(t, f, Limits{Proposed: 8, Attempts: 2})
			_, err := m.Plan(context.Background(), Request{Task: "t"})
			if !errors.Is(err, ErrNoPlan) || !strings.Contains(err.Error(), "2 attempts") {
				t.Fatalf("err = %v", err)
			}
			if len(f.reqs) != 2 {
				t.Fatalf("calls %d, want 2", len(f.reqs))
			}
		})
	}
}

func TestModelHonoursAgentCount(t *testing.T) {
	tests := []struct {
		name    string
		limits  Limits
		agents  int
		replies []string
		want    error
		ask     string
	}{
		{name: "exact", agents: 3, replies: []string{goodThree}, ask: "exactly 3"},
		{name: "too few then right", agents: 3, replies: []string{goodTwo, goodThree}, ask: "exactly 3"},
		{name: "wrong count", agents: 3, replies: []string{goodTwo}, want: ErrAgents, ask: "exactly 3"},
		{name: "over proposed", limits: Limits{Proposed: 2}, replies: []string{goodThree}, want: ErrAgents, ask: "between 1 and 2"},
		{name: "max agents caps", limits: Limits{Proposed: 8, MaxAgents: 2}, replies: []string{goodThree}, want: ErrAgents, ask: "between 1 and 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeModel{replies: tt.replies}
			m, _ := newTestModel(t, f, tt.limits)
			p, err := m.Plan(context.Background(), Request{Task: "t", Agents: tt.agents})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if tt.want == nil && p.Steps() != tt.agents {
				t.Fatalf("steps %d, want %d", p.Steps(), tt.agents)
			}
			if !strings.Contains(f.reqs[0].Messages[0].Text, tt.ask) {
				t.Fatalf("ask %q lacks %q", f.reqs[0].Messages[0].Text, tt.ask)
			}
		})
	}
}

func TestModelCheckAndProviderErrors(t *testing.T) {
	f := &fakeModel{replies: []string{goodTwo}}
	prompts, err := LoadPrompts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("unknown verifier")
	m, err := NewModel(ModelOptions{
		Provider: f, Prompts: prompts, Limits: Limits{Attempts: 2},
		Call:  func() Call { return Call{Model: "m"} },
		Check: func(Plan) error { return refused },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Plan(context.Background(), Request{Task: "t"}); !errors.Is(err, refused) || !errors.Is(err, ErrNoPlan) {
		t.Fatalf("err = %v, want the check's error", err)
	}

	down := fmt.Errorf("upstream down")
	f = &fakeModel{err: down}
	m, _ = newTestModel(t, f, Limits{})
	if _, err := m.Plan(context.Background(), Request{Task: "t"}); !errors.Is(err, down) || len(f.reqs) != 1 {
		t.Fatalf("err = %v after %d calls, want the provider's error at once", err, len(f.reqs))
	}
}

func TestModelStopsWhenObserverStops(t *testing.T) {
	f := &fakeModel{replies: []string{goodTwo}}
	m, _ := newTestModel(t, f, Limits{})
	_, err := m.Plan(context.Background(), Request{Task: "t", Observe: func(domain.Chunk) bool { return false }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewModelRejects(t *testing.T) {
	if _, err := NewModel(ModelOptions{Provider: &fakeModel{}, Call: func() Call { return Call{} }}); !errors.Is(err, ErrOptions) {
		t.Fatalf("err = %v", err)
	}
}
