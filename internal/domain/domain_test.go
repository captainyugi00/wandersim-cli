package domain

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

func TestEnumRoundTrip(t *testing.T) {
	for _, e := range Efforts() {
		b, err := e.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		var got Effort
		if err := got.UnmarshalText(b); err != nil || got != e {
			t.Fatalf("%s: got %v %v", b, got, err)
		}
	}
	if _, err := ParseEffort("ultra"); !errors.Is(err, enum.ErrUnknown) {
		t.Fatalf("err = %v", err)
	}
	if Effort(99).Valid() || Effort(99).String() != "effort(99)" {
		t.Fatal("out-of-range enum must be invalid and printable")
	}
}

func TestRunStatus(t *testing.T) {
	for _, s := range RunStatuses() {
		var back RunStatus
		b, _ := s.MarshalText()
		if err := back.UnmarshalText(b); err != nil || back != s || !s.Valid() {
			t.Fatalf("%s: %v %v", b, back, err)
		}
		if want := s == RunDone || s == RunPartial || s == RunFailed || s == RunCancelled; s.Terminal() != want {
			t.Fatalf("%s terminal = %v", s, s.Terminal())
		}
	}
}

// TestCancelCauses: a cause reads as itself and still counts as a
// cancellation.
func TestCancelCauses(t *testing.T) {
	for _, c := range []CancelCause{ErrInterrupted, ErrTurnEnded, ErrShutdown, ErrStepFailed} {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(c)
		if err := context.Cause(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, c) || err.Error() != string(c) {
			t.Fatalf("%q: cause %v", c, err)
		}
	}
}

func TestEnumJSONInStruct(t *testing.T) {
	m := Model{ID: "glm-5.3-abliterated", Tags: []ModelTag{TagAbliterated}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back Model
	if err := json.Unmarshal(b, &back); err != nil || !back.Has(TagAbliterated) || back.Has(TagUncensored) {
		t.Fatalf("round trip: %s → %+v %v", b, back, err)
	}
}

func TestMicrosString(t *testing.T) {
	tests := map[Micros]string{
		1_600_000: "$1.60",
		15_000:    "$0.015",
		75_000:    "$0.075",
		0:         "$0.00",
		10_000:    "$0.01",
	}
	for in, want := range tests {
		if got := in.String(); got != want {
			t.Errorf("%d → %q, want %q", in, got, want)
		}
	}
}

func TestModelCost(t *testing.T) {
	m := Model{Pricing: Pricing{InputPerM: 400_000, OutputPerM: 1_600_000}}
	u := Usage{InputTokens: 1_000_000, OutputTokens: 500_000, ThinkingTokens: 500_000}
	if got, want := m.Cost(u), Micros(2_000_000); got != want {
		t.Fatalf("cost = %v, want %v", got, want)
	}
	cached := Model{Pricing: Pricing{InputPerM: 400_000, CachedInputPerM: 100_000}}
	if got, want := cached.Cost(Usage{InputTokens: 2_000_000, CachedInputTokens: 1_000_000}), Micros(500_000); got != want {
		t.Fatalf("cached cost = %v, want %v", got, want)
	}
	if got, want := m.Cost(Usage{InputTokens: 1_000_000, CachedInputTokens: 1_000_000}), Micros(400_000); got != want {
		t.Fatalf("no cached rate must bill input rate: %v, want %v", got, want)
	}
	if got := CostOf(1, 15_000); got != 1 {
		t.Fatalf("fractional micro-dollars must round up, got %d", got)
	}
}

func TestAccumulator(t *testing.T) {
	var a Accumulator
	call := ToolCall{ID: "c1", Name: "read_file", Args: json.RawMessage(`{}`)}
	for _, c := range []Chunk{
		ThinkingDelta{Text: "hmm "},
		ThinkingDelta{Text: "ok"},
		TextDelta{Text: "hello "},
		TextDelta{Text: "world"},
		ToolCallChunk{Call: call},
		UsageChunk{Usage: Usage{InputTokens: 3}},
		UsageChunk{Usage: Usage{OutputTokens: 4}},
		DoneChunk{Reason: StopToolUse},
	} {
		a.Add(c)
	}
	at := time.Unix(0, 0)
	m := a.Message("m1", at)
	if m.Role != RoleAssistant || m.Text != "hello world" || m.Thinking != "hmm ok" {
		t.Fatalf("message = %+v", m)
	}
	if len(m.ToolCalls) != 1 || m.Usage.Total() != 7 || a.Stop() != StopToolUse {
		t.Fatalf("calls=%v usage=%v stop=%v", m.ToolCalls, m.Usage, a.Stop())
	}
}

func TestEventMeta(t *testing.T) {
	meta := Meta{Session: "s", Agent: "a"}
	var e Event = AgentSaid{Meta: meta, To: "b", Text: "done"}
	if e.EventMeta() != meta {
		t.Fatal("meta not exposed")
	}
}

func TestTypedIDs(t *testing.T) {
	id := NewID[SessionID]("abc")
	if string(id) != "abc" {
		t.Fatal(id)
	}
	if !AgentDone.Terminal() || AgentWorking.Terminal() {
		t.Fatal("terminal statuses")
	}
}

func TestEstimateTokens(t *testing.T) {
	tests := map[string]int64{"": 0, "a": 1, "abcd": 1, "abcde": 2, "héllo wörld": 3}
	for in, want := range tests {
		if got := EstimateTokens(in); got != want {
			t.Errorf("EstimateTokens(%q) = %d, want %d", in, got, want)
		}
	}
}
