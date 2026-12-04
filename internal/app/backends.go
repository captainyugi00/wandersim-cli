package app

import (
	"errors"
	"fmt"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/mock"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/resilience"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// modeBackend is everything that depends on the provider mode: who answers
// model calls and who plans swarms. Each mode registers one in
// newBackends, and every field must be set: a mode without a real
// implementation of something fails startup instead of borrowing a
// scripted one (docs/adr/0009).
type modeBackend struct {
	// provider builds the model provider every agent calls.
	provider func(providerDeps) (ports.Provider, error)
	// planner builds the swarm planner.
	planner func(plannerDeps) (plan.Planner, error)
}

// providerDeps are what a provider is built from.
type providerDeps struct {
	cfg       config.Config
	catalogue []domain.Model
	transport ports.Transport
	keys      ports.KeySource
	gate      *upstream.Gate
	ids       ports.IDSource
}

// errNoBackend is returned when a provider mode has no complete backend.
var errNoBackend = errors.New("app: no complete backend for provider mode")

// newBackends registers each provider mode's backend and checks every
// mode has a complete one.
func newBackends() (*registry.Registry[string, modeBackend], error) {
	// Keyed by the mode's name: the registry refuses zero keys, and
	// wandersim is the mode enum's zero value.
	reg := registry.New[string, modeBackend]("provider backend")
	for _, e := range []struct {
		mode domain.ProviderMode
		b    modeBackend
	}{
		{domain.ProviderWandersim, modeBackend{provider: apiProvider, planner: modelPlanner}},
		{domain.ProviderMock, modeBackend{provider: mockProvider, planner: scriptedPlanner}},
	} {
		if err := reg.Register(e.mode.String(), e.b); err != nil {
			return nil, err
		}
	}
	for _, mode := range domain.ProviderModes() {
		b, ok := reg.Get(mode.String())
		if !ok || b.provider == nil || b.planner == nil {
			return nil, fmt.Errorf("%w %s", errNoBackend, mode)
		}
	}
	return reg, nil
}

// backendFor returns mode's backend.
func backendFor(mode domain.ProviderMode) (modeBackend, error) {
	reg, err := newBackends()
	if err != nil {
		return modeBackend{}, err
	}
	b, ok := reg.Get(mode.String())
	if !ok {
		return modeBackend{}, fmt.Errorf("%w %s", errNoBackend, mode)
	}
	return b, nil
}

// apiProvider is the wandersim API behind the account-wide gate and the
// retry middleware; every call fails with ports.ErrNoAPIKey while no key
// is set. No mock is built.
func apiProvider(d providerDeps) (ports.Provider, error) {
	gated := resilience.SystemDeps()
	gated.Gate = d.gate.Acquire
	api := resilience.Wrap(wandersimAPI(d.cfg, d.catalogue, d.transport, d.keys), d.cfg.Retry, gated)
	return upstream.Only(domain.ProviderWandersim, d.keys, api), nil
}

// mockProvider is the scripted mock behind its own retry middleware,
// for api.provider mock only. It is not gated: it sends nothing.
func mockProvider(d providerDeps) (ports.Provider, error) {
	scenes, err := mock.Load(assets.FS())
	if err != nil {
		return nil, err
	}
	notes, err := mock.LoadNotes(assets.FS())
	if err != nil {
		return nil, err
	}
	p, err := mock.New(mock.Options{
		Models: d.catalogue, Scenes: scenes, Notes: notes, TokenDelay: d.cfg.Mock.TokenDelay.Std(), IDs: d.ids,
	})
	if err != nil {
		return nil, err
	}
	return upstream.Only(domain.ProviderMock, d.keys, resilience.Wrap(p, d.cfg.Retry, resilience.SystemDeps())), nil
}

// scriptedPlanner fills the templates in fixtures/plans.json: for the
// mock provider only.
func scriptedPlanner(plannerDeps) (plan.Planner, error) {
	scripts, err := plan.LoadScripts(assets.FS())
	if err != nil {
		return nil, err
	}
	return plan.NewScripted(scripts)
}
