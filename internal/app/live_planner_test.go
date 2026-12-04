package app

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/resilience"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// The live planner test plans a small task with the real API, through
// the real wreq sidecar and the same gate and retries the app wires. It
// runs only with WANDERSIM_API_IT=1 and a key in WANDERSIM_API_KEY, on
// the cheapest model with a small answer cap:
//
//	WANDERSIM_API_IT=1 go test -run LivePlanner -v ./internal/app
//
// It never prints the key.
const (
	livePlanModel     = domain.ModelID("glm-5.3-flash")
	livePlanMaxTokens = 4096
	livePlanTimeout   = 3 * time.Minute
	livePlanAgents    = 3
)

func TestLivePlanner(t *testing.T) {
	if os.Getenv(config.LiveTestEnv) != "1" {
		t.Skip("set " + config.LiveTestEnv + "=1 to call the real API")
	}
	cfg, err := config.Load(config.Env{}) // WANDERSIM_TRANSPORT__PYTHON etc. apply
	if err != nil {
		t.Fatal(err)
	}
	if liveKey == "" {
		t.Skip(cfg.API.KeyEnv + " is not set")
	}
	cfg.API.MaxTokens = livePlanMaxTokens
	dir, err := wreq.Install(sidecar.FS(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := wreq.New(wreq.FromConfig(cfg.Transport, dir))
	t.Cleanup(func() { _ = tr.Close() })
	catalogue, err := wandersim.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	gate := upstream.NewGate(cfg.API.MaxConcurrent)
	gated := resilience.SystemDeps()
	gated.Gate = gate.Acquire
	provider := resilience.Wrap(wandersimAPI(cfg, catalogue, tr, fakeKeys{key: domain.APIKey(liveKey)}), cfg.Retry, gated)

	var spent domain.Usage
	var thinking, calls int
	pl, err := modelPlanner(plannerDeps{
		cfg: cfg, provider: provider,
		call:  func() plan.Call { return plan.Call{Model: livePlanModel, Effort: domain.EffortLow} },
		spend: func(u domain.Usage) { spent, calls = spent.Add(u), calls+1 },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), livePlanTimeout)
	defer cancel()
	for _, agents := range []int{0, livePlanAgents} {
		p, err := pl.Plan(ctx, plan.Request{
			Task:   "add a --json flag to the version command and document it in the README",
			Agents: agents,
			Observe: func(c domain.Chunk) bool {
				if d, ok := c.(domain.ThinkingDelta); ok {
					thinking += len(d.Text)
				}
				return true
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if agents > 0 && p.Steps() != agents {
			t.Fatalf("plan has %d steps, asked for %d", p.Steps(), agents)
		}
		for _, l := range p.Layers {
			for _, s := range l.Steps {
				t.Logf("agents=%d %s %-10s %-9s deps=%v %q", agents, l.ID, s.ID, s.Category, s.Deps, s.Brief)
			}
		}
	}
	t.Logf("%d usage reports for 2 plans, usage %+v, thinking %d chars", calls, spent, thinking)
	if spent.Total() == 0 {
		t.Fatal("planning usage was not metered")
	}
}
