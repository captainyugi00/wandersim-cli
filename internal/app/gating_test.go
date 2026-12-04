package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// TestEveryModeHasACompleteBackend: startup refuses a provider mode
// without a real implementation of every mode-dependent component.
func TestEveryModeHasACompleteBackend(t *testing.T) {
	reg, err := newBackends()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range domain.ProviderModes() {
		if b, ok := reg.Get(mode.String()); !ok || b.provider == nil || b.planner == nil {
			t.Fatalf("mode %s has no complete backend", mode)
		}
	}
	if _, err := backendFor(domain.ProviderMode(len(domain.ProviderModes()))); !errors.Is(err, errNoBackend) {
		t.Fatalf("unknown mode: %v, want errNoBackend", err)
	}
}

// TestWandersimModeReachesNothingScripted builds the app's wiring with
// the wandersim provider, a fake transport and a key, and checks nothing
// scripted can answer: the provider is the API (the mock was never
// built: without a key calls fail instead of being answered), and the
// planner is the model planner, whose requests reach the API.
func TestWandersimModeReachesNothingScripted(t *testing.T) {
	ctx := context.Background()
	cfg := config.Defaults()
	if cfg.API.Provider != domain.ProviderWandersim {
		t.Fatalf("default provider %s, want wandersim", cfg.API.Provider)
	}
	rt, err := newStack(ctx, cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	// The stack's own provider, with no key: it fails, nothing answers.
	for _, err := range rt.provider.Stream(ctx, domain.Request{Model: "glm-5.3-flash"}) {
		if !errors.Is(err, ports.ErrNoAPIKey) {
			t.Fatalf("stack provider without a key: %v, want ErrNoAPIKey", err)
		}
	}
	pl, err := rt.backend.planner(plannerDeps{cfg: cfg})
	if err == nil {
		t.Fatalf("a planner without a provider must not build: %T", pl)
	}

	// The same backend over a fake transport and a key.
	models, err := wandersim.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	api, keys := &slowAPI{}, &settableKeys{}
	keys.key.Store("ws_gating_test_key_1234")
	provider, err := rt.backend.provider(providerDeps{
		cfg: cfg, catalogue: models, transport: api, keys: keys, gate: upstream.NewGate(1), ids: ports.RandomIDs{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := streamText(t, provider); got != "api" || api.calls.Load() != 1 {
		t.Fatalf("provider answered %q with %d API calls, want the API", got, api.calls.Load())
	}
	pl, err = rt.backend.planner(plannerDeps{
		cfg: cfg, provider: provider, gov: rt.gov,
		call: func() plan.Call { return plan.Call{Model: "glm-5.3-flash"} },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pl.(*plan.Model); !ok {
		t.Fatalf("planner is %T, want *plan.Model", pl)
	}
	// The fake API answers "api", not a plan: planning fails after its
	// attempts, every one sent to the API, and never falls back.
	_, err = pl.Plan(ctx, plan.Request{Task: "refactor the parser"})
	if !errors.Is(err, plan.ErrNoPlan) || api.calls.Load() != 1+int64(cfg.Swarm.Planner.Attempts) {
		t.Fatalf("plan: %v after %d API calls", err, api.calls.Load())
	}
}

// TestMockModeIsScripted: the mock mode, chosen explicitly, plans from
// templates and answers from scenes, and never calls the API.
func TestMockModeIsScripted(t *testing.T) {
	cfg := mockConfig()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	rt, err := newStack(context.Background(), cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	if got := streamText(t, rt.provider); !strings.Contains(got, "mock provider") {
		t.Fatalf("mock answered %q", got)
	}
	pl, err := rt.backend.planner(plannerDeps{cfg: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pl.(*plan.Scripted); !ok {
		t.Fatalf("planner is %T, want *plan.Scripted", pl)
	}
}
