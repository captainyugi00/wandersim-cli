package permission

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(0, 0) }

// answers replies with a fixed decision and counts questions.
type answers struct {
	d   domain.Decision
	err error
	n   int
}

func (a *answers) Ask(context.Context, Request) (domain.Decision, error) {
	a.n++
	return a.d, a.err
}

type events struct{ got []domain.PermissionDecided }

func (e *events) Publish(ev domain.Event) int {
	e.got = append(e.got, ev.(domain.PermissionDecided))
	return 1
}

var rules = config.Permissions{
	Ask:   []domain.ToolEffect{domain.EffectWrite, domain.EffectExec},
	Allow: []domain.ToolName{"format"},
	Deny:  []domain.ToolName{"rm_rf"},
}

func req(name domain.ToolName, effect domain.ToolEffect) Request {
	return Request{Agent: "main", Call: domain.ToolCall{ID: "c", Name: name}, Effect: effect}
}

func TestDecide(t *testing.T) {
	tests := []struct {
		name   string
		r      Request
		answer domain.Decision
		want   domain.Decision
		src    domain.DecisionSource
		asked  bool
	}{
		{"deny rule wins", req("rm_rf", domain.EffectRead), domain.AllowOnce, domain.Deny, domain.ByRule, false},
		{"allow rule", req("format", domain.EffectWrite), domain.Deny, domain.AllowOnce, domain.ByRule, false},
		{"reads never ask", req("read_file", domain.EffectRead), domain.Deny, domain.AllowOnce, domain.ByRule, false},
		{"effect not in ask list", req("fetch", domain.EffectNet), domain.Deny, domain.AllowOnce, domain.ByRule, false},
		{"writes ask", req("write_file", domain.EffectWrite), domain.Deny, domain.Deny, domain.ByUser, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, ev := &answers{d: tt.answer}, &events{}
			g := NewGate(NewRuleSet(rules), a, ev, clock{}, "s")
			d, err := g.Decide(context.Background(), tt.r)
			if err != nil || d != tt.want || (a.n == 1) != tt.asked {
				t.Fatalf("decision %v err %v asked %d", d, err, a.n)
			}
			recs := g.Records()
			if len(recs) != 1 || recs[0].Source != tt.src || len(ev.got) != 1 || ev.got[0].Source != tt.src {
				t.Fatalf("records %+v events %+v", recs, ev.got)
			}
		})
	}
}

func TestAlwaysGrantsForTheSession(t *testing.T) {
	a := &answers{d: domain.AllowAlways}
	g := NewGate(NewRuleSet(rules), a, nil, clock{}, "s")
	for range 3 {
		d, err := g.Decide(context.Background(), req("write_file", domain.EffectWrite))
		if err != nil || !d.Allowed() {
			t.Fatal(d, err)
		}
	}
	if a.n != 1 {
		t.Fatalf("asked %d times, want once", a.n)
	}
	if recs := g.Records(); recs[1].Source != domain.ByGrant {
		t.Fatalf("later calls are settled by the grant: %+v", recs)
	}
	g.Revoke("write_file")
	_, _ = g.Decide(context.Background(), req("write_file", domain.EffectWrite))
	if a.n != 2 {
		t.Fatal("revoke must ask again")
	}
	other := NewGate(NewRuleSet(rules), a, nil, clock{}, "s2")
	_, _ = other.Decide(context.Background(), req("write_file", domain.EffectWrite))
	if a.n != 3 {
		t.Fatal("grants do not cross sessions")
	}
}

func TestAskErrorDenies(t *testing.T) {
	g := NewGate(NewRuleSet(rules), &answers{err: context.Canceled}, nil, clock{}, "s")
	d, err := g.Decide(context.Background(), req("write_file", domain.EffectWrite))
	if !errors.Is(err, context.Canceled) || d.Allowed() {
		t.Fatal(d, err)
	}
}

type tools struct{ ran int }

func (t *tools) Specs() []domain.ToolSpec {
	return []domain.ToolSpec{{Name: "write_file", Effect: domain.EffectWrite}, {Name: "read_file", Effect: domain.EffectRead}}
}

func (t *tools) Run(_ context.Context, c domain.ToolCall) domain.ToolResult {
	t.ran++
	return domain.ToolResult{CallID: c.ID, Content: "ok"}
}

func TestGuard(t *testing.T) {
	inner := &tools{}
	g := NewGate(NewRuleSet(rules), &answers{d: domain.Deny}, nil, clock{}, "s")
	guarded := Guard(inner, g, "main")
	if res := guarded.Run(context.Background(), domain.ToolCall{ID: "1", Name: "write_file"}); !res.IsError || res.Content != deniedResult || inner.ran != 0 {
		t.Fatalf("denied write ran: %+v", res)
	}
	if res := guarded.Run(context.Background(), domain.ToolCall{ID: "2", Name: "read_file"}); res.IsError || inner.ran != 1 {
		t.Fatalf("read must run: %+v", res)
	}
	if res := guarded.Run(context.Background(), domain.ToolCall{ID: "3", Name: "mystery"}); !res.IsError {
		t.Fatal("unknown tools are treated as exec and asked about")
	}
	if Guard(nil, g, "main") != nil {
		t.Fatal("no tools stay no tools")
	}
}

func TestRuleChangesApplyAtOnce(t *testing.T) {
	set := NewRuleSet(rules)
	a := &answers{d: domain.AllowOnce}
	g := NewGate(set, a, nil, clock{}, "s")
	write := Request{Agent: "main", Call: domain.ToolCall{Name: "write_file"}, Effect: domain.EffectWrite}
	stored := set.Set("write_file", RuleDeny)
	if d, _ := g.Decide(context.Background(), write); d != domain.Deny || !slices.Contains(stored.Deny, "write_file") {
		t.Fatalf("a deny rule applies to an open gate: %v %+v", d, stored)
	}
	set.Set("write_file", RuleAllow)
	if d, _ := g.Decide(context.Background(), write); d != domain.AllowOnce || a.n != 0 {
		t.Fatalf("switching to allow replaces the deny: %v", d)
	}
	stored = set.Set("write_file", RuleDefault)
	if d, err := g.Decide(context.Background(), write); err != nil || d != domain.AllowOnce || a.n != 1 || slices.Contains(stored.Allow, "write_file") {
		t.Fatalf("default asks again for a write: asked %d %+v", a.n, stored)
	}
	if set.Rule("write_file") != RuleDefault || len(Rules()) != 3 {
		t.Fatal("rules")
	}
}
