package app

import (
	"context"
	"iter"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/intent"
)

// chatOnly is the single-agent path in router tests.
type chatOnly struct{ sent []string }

func (c *chatOnly) Send(_ context.Context, text string) iter.Seq2[domain.Chunk, error] {
	c.sent = append(c.sent, text)
	return func(yield func(domain.Chunk, error) bool) { yield(domain.TextDelta{Text: "single"}, nil) }
}

// agree accepts every swarm with a fixed size.
type agree int

func (n agree) Consent(context.Context, intent.Question) (intent.Answer, error) {
	return intent.Answer{Swarm: true, Agents: int(n)}, nil
}

// TestRouterRunsTheSwarm: an agentic prompt the user accepts runs as a
// real swarm of the chosen size and streams its progress; chat stays
// with the single agent.
func TestRouterRunsTheSwarm(t *testing.T) {
	cfg := mockConfig()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	r := newSwarmRig(t, cfg, false)
	single := &chatOnly{}
	mgr, err := newRuns(cfg.Swarm, r.rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	route, err := newRouter(cfg.Swarm, r.sw, mustScripted(t), mgr, func() domain.SessionID { return "main-session" }, single, agree(6), nil)
	if err != nil {
		t.Fatal(err)
	}
	var last domain.SwarmProgress
	var text strings.Builder
	for c, err := range route.Send(context.Background(), "refactor the parser and fix its tests") {
		if err != nil {
			t.Fatal(err)
		}
		switch c := c.(type) {
		case domain.SwarmProgress:
			last = c
		case domain.TextDelta:
			text.WriteString(c.Text)
		}
	}
	agents := 0
	for _, l := range last.Layers {
		for _, s := range l.Steps {
			agents++
			if s.Status != domain.AgentDone {
				t.Fatalf("step %s ended %s", s.Step, s.Status)
			}
		}
	}
	if agents != 6 || len(single.sent) != 0 || !strings.Contains(text.String(), "6 agents") {
		t.Fatalf("agents=%d single=%v text=%q", agents, single.sent, text.String())
	}
	for _, err := range route.Send(context.Background(), "what is this repo?") {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(single.sent) != 1 {
		t.Fatalf("chat should go to the single agent: %v", single.sent)
	}
}
