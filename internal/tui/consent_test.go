package tui

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/intent"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
)

// swarmProgress is a fixed swarm mid-run.
var swarmProgress = domain.SwarmProgress{Layers: []domain.LayerProgress{
	{Layer: "layer-1", Status: domain.AgentDone, Done: 1, Total: 1, Steps: []domain.StepProgress{
		{Step: "survey", Agent: "r/survey", Brief: "map the code", Status: domain.AgentDone, Note: "verified"},
	}},
	{Layer: "layer-2", Status: domain.AgentIdle, Total: 8, Steps: func() []domain.StepProgress {
		out := make([]domain.StepProgress, 8)
		for i := range out {
			out[i] = domain.StepProgress{Step: domain.StepID(fmt.Sprintf("edit.%d", i+1)), Brief: "make the change", Status: domain.AgentIdle}
		}
		return out
	}()},
}}

// consenting is a Runner that asks the swarm question, then reports the
// answer and, for a swarm, one progress snapshot.
type consenting struct{ prompts *Prompts }

func (c consenting) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		a, err := c.prompts.Consent(ctx, intent.Question{Task: text, Score: 0.9, Agents: 4})
		if err != nil {
			yield(nil, err)
			return
		}
		if a.Swarm && !yield(swarmProgress, nil) {
			return
		}
		yield(domain.TextDelta{Text: fmt.Sprintf("swarm=%v agents=%d", a.Swarm, a.Agents)}, nil)
	}
}

func consentModel(t *testing.T) (*Model, harness) {
	t.Helper()
	prompts := NewPrompts()
	m := testModel(t, consenting{prompts: prompts})
	m.opts.Prompts = prompts
	m.opts.UI.SwarmRows = 3
	h := harness{m: m, Runner: teaexec.New(t, m, func() { m.interrupt() })}
	press(m, "g", "o")
	h.Send(keyMsg("enter"), h.asking)
	return m, h
}

func TestConsentCardGolden(t *testing.T) {
	m, r := consentModel(t)
	golden.Assert(t, "consent_open", screen(m))
	r.press("1")
	r.press("2")
	golden.Assert(t, "consent_typed", screen(m))
	r.answer("enter")
	golden.Assert(t, "consent_swarm", screen(m))
}

func TestConsentAnswers(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want string
	}{
		{"enter accepts the proposal", []string{"enter"}, "swarm=true agents=4"},
		{"right adds an agent", []string{"right", "enter"}, "swarm=true agents=5"},
		{"left never goes below one", []string{"left", "left", "left", "left", "left", "enter"}, "swarm=true agents=1"},
		{"digits replace then append", []string{"2", "5", "0", "enter"}, "swarm=true agents=250"},
		{"backspace drops a digit", []string{"backspace", "7", "enter"}, "swarm=true agents=7"},
		{"down picks single", []string{"down", "enter"}, "swarm=false agents=0"},
		{"esc keeps single", []string{"esc"}, "swarm=false agents=0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, r := consentModel(t)
			last := len(tt.keys) - 1
			for _, k := range tt.keys[:last] {
				r.press(k)
			}
			r.answer(tt.keys[last])
			if s := screen(m); !strings.Contains(s, tt.want) {
				t.Fatalf("want %q:\n%s", tt.want, s)
			}
		})
	}
}

func TestConsentNeedsAgents(t *testing.T) {
	m, r := consentModel(t)
	r.press("backspace")
	r.press("enter")
	if !r.asking() {
		t.Fatal("a swarm of no agents must not be accepted")
	}
	r.press("3")
	r.answer("enter")
	if !strings.Contains(screen(m), "swarm=true agents=3") {
		t.Fatalf("typed count:\n%s", screen(m))
	}
}

func TestConsentUnansweredWhenTurnEnds(t *testing.T) {
	m, r := consentModel(t)
	m.turn.cancel()
	r.Run(nil, r.idle)
	if !strings.Contains(screen(m), "not answered") {
		t.Fatalf("an open question must close when the turn ends:\n%s", screen(m))
	}
}
