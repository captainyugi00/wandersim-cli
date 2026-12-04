package mock

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// seqIDs mints c1, c2, ... so streams are reproducible.
type seqIDs struct{ n atomic.Int64 }

func (s *seqIDs) NewID() string { return "c" + strconv.FormatInt(s.n.Add(1), 10) }

// script loads the catalogue and the scenes.
func script(tb testing.TB) ([]domain.Model, []Scene) {
	tb.Helper()
	models, err := wandersim.LoadCatalogue(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	scenes, err := Load(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	return models, scenes
}

func newProvider(t *testing.T, delay time.Duration) *Provider {
	t.Helper()
	models, scenes := script(t)
	p, err := New(Options{Models: models, Scenes: scenes, TokenDelay: delay, IDs: &seqIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func user(text string) domain.Message { return domain.Message{Role: domain.RoleUser, Text: text} }

// run drains a stream into an accumulator and the raw chunk list.
func run(t *testing.T, p *Provider, req domain.Request) ([]domain.Chunk, domain.Message) {
	t.Helper()
	var chunks []domain.Chunk
	var acc domain.Accumulator
	for c, err := range p.Stream(context.Background(), req) {
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, c)
		acc.Add(c)
	}
	return chunks, acc.Message("m", time.Time{})
}

func TestCatalogueLoads(t *testing.T) {
	p := newProvider(t, 0)
	models, err := p.Models(context.Background())
	if err != nil || len(models) == 0 {
		t.Fatalf("models = %d, %v", len(models), err)
	}
	for _, m := range models {
		if m.ID == "" || m.ContextTokens <= 0 || m.Pricing.InputPerM <= 0 || m.Pricing.OutputPerM <= 0 {
			t.Errorf("incomplete catalogue entry %+v", m)
		}
		for _, tag := range m.Tags {
			if !tag.Valid() {
				t.Errorf("%s: invalid tag %v", m.ID, tag)
			}
		}
	}
	models[0].ID = "mutated"
	again, _ := p.Models(context.Background())
	if again[0].ID == "mutated" {
		t.Fatal("Models must return a copy")
	}
}

func TestScenes(t *testing.T) {
	tests := []struct {
		name         string
		msgs         []domain.Message
		effort       domain.Effort
		wantThinking bool
		wantText     string // substring
		wantCalls    int
		wantStop     domain.StopReason
	}{
		{"greeting thinks at medium", []domain.Message{user("Hello there!")}, domain.EffortMedium, true, "mock provider", 0, domain.StopEnd},
		{"no thinking at low effort", []domain.Message{user("hey")}, domain.EffortLow, false, "mock provider", 0, domain.StopEnd},
		{"coding task calls a tool", []domain.Message{user("please refactor the session")}, domain.EffortHigh, true, "", 1, domain.StopToolUse},
		{"after tools answers", []domain.Message{
			user("fix the bug"),
			{Role: domain.RoleAssistant, ToolCalls: []domain.ToolCall{{ID: "c1", Name: "read_file"}}},
			{Role: domain.RoleTool, ToolResult: &domain.ToolResult{CallID: "c1", Content: "# readme"}},
		}, domain.EffortHigh, false, "Here is the plan", 0, domain.StopEnd},
		{"fallback", []domain.Message{user("what is the meaning of life")}, domain.EffortMax, true, "scripted", 0, domain.StopEnd},
		{"substring is not a word match", []domain.Message{user("this")}, domain.EffortLow, false, "scripted", 0, domain.StopEnd},
	}
	p := newProvider(t, 0)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks, msg := run(t, p, domain.Request{Messages: tt.msgs, Effort: tt.effort})
			if (msg.Thinking != "") != tt.wantThinking {
				t.Errorf("thinking = %q, want present=%v", msg.Thinking, tt.wantThinking)
			}
			if tt.wantText != "" && !strings.Contains(msg.Text, tt.wantText) {
				t.Errorf("text %q lacks %q", msg.Text, tt.wantText)
			}
			if tt.wantText == "" && msg.Text != "" {
				t.Errorf("unexpected text %q", msg.Text)
			}
			if len(msg.ToolCalls) != tt.wantCalls {
				t.Errorf("tool calls = %d, want %d", len(msg.ToolCalls), tt.wantCalls)
			}
			done, ok := chunks[len(chunks)-1].(domain.DoneChunk)
			if !ok || done.Reason != tt.wantStop {
				t.Errorf("last chunk = %#v, want Done(%v)", chunks[len(chunks)-1], tt.wantStop)
			}
			if msg.Usage.InputTokens <= 0 || msg.Usage.OutputTokens <= 0 {
				t.Errorf("usage not reported: %+v", msg.Usage)
			}
			if tt.wantThinking && msg.Usage.ThinkingTokens <= 0 {
				t.Errorf("thinking tokens not counted: %+v", msg.Usage)
			}
		})
	}
}

func TestStreamsTokenByToken(t *testing.T) {
	p := newProvider(t, 0)
	chunks, msg := run(t, p, domain.Request{Messages: []domain.Message{user("hi")}, Effort: domain.EffortLow})
	var deltas int
	for _, c := range chunks {
		if _, ok := c.(domain.TextDelta); ok {
			deltas++
		}
	}
	if want := len(slices.Collect(Tokens(msg.Text))); deltas != want || deltas < 2 {
		t.Fatalf("text arrived in %d deltas, want one per token (%d)", deltas, want)
	}
}

func TestDeterministic(t *testing.T) {
	req := domain.Request{Messages: []domain.Message{user("implement it")}, Effort: domain.EffortHigh}
	_, a := run(t, newProvider(t, 0), req)
	_, b := run(t, newProvider(t, 0), req)
	if a.Thinking != b.Thinking || a.Text != b.Text || a.Usage != b.Usage ||
		len(a.ToolCalls) != 1 || a.ToolCalls[0].ID != b.ToolCalls[0].ID {
		t.Fatalf("streams differ:\n%+v\n%+v", a, b)
	}
}

func TestCancellation(t *testing.T) {
	p := newProvider(t, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got int
	var last error
	for c, err := range p.Stream(ctx, domain.Request{Messages: []domain.Message{user("hello")}, Effort: domain.EffortHigh}) {
		if err != nil {
			last = err
			continue
		}
		if _, ok := c.(domain.DoneChunk); ok {
			t.Fatal("stream finished despite cancellation")
		}
		if got++; got == 3 {
			cancel()
		}
	}
	if !errors.Is(last, context.Canceled) {
		t.Fatalf("last error = %v, want context.Canceled", last)
	}
}

func TestBreakStopsStream(t *testing.T) {
	p := newProvider(t, 0)
	n := 0
	for _, err := range p.Stream(context.Background(), domain.Request{Messages: []domain.Message{user("hello")}, Effort: domain.EffortHigh}) {
		if err != nil {
			t.Fatal(err)
		}
		if n++; n == 2 {
			break
		}
	}
	if n != 2 {
		t.Fatalf("consumed %d chunks", n)
	}
}

func TestPacing(t *testing.T) {
	const delay = 5 * time.Millisecond
	p := newProvider(t, delay)
	start := time.Now()
	chunks, _ := run(t, p, domain.Request{Messages: []domain.Message{user("hi")}, Effort: domain.EffortLow})
	if elapsed, min := time.Since(start), time.Duration(len(chunks)-2)*delay; elapsed < min {
		t.Fatalf("stream took %v, want at least %v", elapsed, min)
	}
}

func TestNewValidates(t *testing.T) {
	ids := &seqIDs{}
	fallback := Scene{Name: "f", Text: "x"}
	tests := []struct {
		name string
		opts Options
		want error
	}{
		{"no ids", Options{Scenes: []Scene{fallback}}, ErrNoIDs},
		{"no fallback", Options{IDs: ids, Scenes: []Scene{{Name: "a", Match: []string{"a"}, Text: "x"}}}, ErrNoFallback},
		{"empty scene", Options{IDs: ids, Scenes: []Scene{{Name: "e"}}}, ErrEmptyScene},
		{"tools without after", Options{IDs: ids, Scenes: []Scene{{Name: "t", ToolCalls: []ScriptedCall{{Name: "x"}}}}}, ErrNoAfterText},
	}
	for _, tt := range tests {
		if _, err := New(tt.opts); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestNotesOpenTheFirstReply(t *testing.T) {
	// The shipped scenes need no notes; they must still load.
	if _, err := LoadNotes(assets.FS()); err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Scenes: []Scene{{Name: "f", Text: "answer"}}, Notes: []Note{{When: "no prompt", Text: "heads up"}}, IDs: &seqIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	text := func(req domain.Request) string {
		var b strings.Builder
		for c, err := range p.Stream(context.Background(), req) {
			if err != nil {
				t.Fatal(err)
			}
			if d, ok := c.(domain.TextDelta); ok {
				b.WriteString(d.Text)
			}
		}
		return b.String()
	}
	user := []domain.Message{{Role: domain.RoleUser, Text: "hi"}}
	if got := text(domain.Request{System: "x no prompt y", Messages: user}); got != "heads up\n\nanswer" {
		t.Fatalf("first reply: %q", got)
	}
	later := append([]domain.Message{{Role: domain.RoleUser}, {Role: domain.RoleAssistant}}, user...)
	if got := text(domain.Request{System: "x no prompt y", Messages: later}); got != "answer" {
		t.Fatalf("later replies: %q", got)
	}
	if got := text(domain.Request{System: "all set", Messages: user}); got != "answer" {
		t.Fatalf("no trigger: %q", got)
	}
}

func TestTokens(t *testing.T) {
	tests := map[string][]string{
		"":                 nil,
		"one":              {"one"},
		"hello world":      {"hello", " world"},
		"  lead\n\ntrail ": {"  lead", "\n\ntrail", " "},
	}
	for in, want := range tests {
		if got := slices.Collect(Tokens(in)); !slices.Equal(got, want) {
			t.Errorf("Tokens(%q) = %q, want %q", in, got, want)
		}
		if got := strings.Join(slices.Collect(Tokens(in)), ""); got != in {
			t.Errorf("tokens of %q do not rejoin: %q", in, got)
		}
	}
}

func BenchmarkStream(b *testing.B) {
	models, scenes := script(b)
	p, err := New(Options{Models: models, Scenes: scenes, IDs: &seqIDs{}})
	if err != nil {
		b.Fatal(err)
	}
	req := domain.Request{Messages: []domain.Message{user("hello")}, Effort: domain.EffortHigh}
	b.ReportAllocs()
	for b.Loop() {
		for _, err := range p.Stream(context.Background(), req) {
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}
