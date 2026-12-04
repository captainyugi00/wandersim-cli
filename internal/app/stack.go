package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/cdp"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/diskstore"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/journal"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/mw/mailbox"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// sessionsDir is where transcripts live under the state directory.
const sessionsDir = "sessions"

// ErrUnknownModel is returned when the configured model is not in the
// catalogue.
var ErrUnknownModel = errors.New("app: unknown model")

// stack is the middleware stack every agent runs on: one provider,
// store, bus, meter and governor shared by all sessions.
type stack struct {
	cfg      config.Config
	models   []domain.Model
	provider ports.Provider
	// backend is the configured provider mode's: what built provider,
	// and what builds the swarm planner.
	backend modeBackend
	// transport is the one wreq sidecar transport every API call shares.
	transport ports.Transport
	// gate bounds API requests in flight across the account, adapting
	// its limit to the upstream's load; /status shows it.
	gate *upstream.Gate
	// procs registers every command the agents start, for the thread list.
	procs  *procs.Registry
	store  *diskstore.Store
	events *bus.Bus[domain.Event]
	meter  *meter.Meter
	gov    *governor.Governor
	// live tracks agent heartbeats and reaps hung agents.
	live *liveness.Tracker
	// obscura is the one browser process every agent shares; it starts
	// on the first browser call (docs/adr/0005).
	obscura *obscura.Manager
	// browsing says whether obscura is installed; while it is not, the
	// browser tools are hidden.
	browsing *browserState
	// browser drives pages in obscura over CDP; pages carries what it
	// shows to the live page view.
	browser ports.Browser
	pages   *tui.PageFeed
	// journal keeps recent events for agents to read.
	journal *journal.Journal
	clock   ports.Clock
	ids     ports.IDSource
	// changes records which files each agent wrote, for diff-scope.
	changes *executor.Changes
	// mail holds every running agent's mailbox.
	mail *mailbox.Mailboxes
	// roster keeps every agent's live state for /agents.
	roster *roster.Roster
	// keys is the wandersim API key, read on every call: the
	// environment's, or the one /login saved.
	keys ports.KeyStore
	// modelsWith lists the wandersim catalogue with the key from src;
	// /login checks a key with it before saving.
	modelsWith func(ctx context.Context, src ports.KeySource) ([]domain.Model, error)
	// host is the shell every shell tool runs, as configured for this OS.
	host tools.Host
}

// newStack wires the stack for cfg, keeping state under stateDir. The
// provider and the planner come from the configured mode's backend only
// (api.provider; docs/adr/0009): in wandersim mode the mock is never
// built.
func newStack(ctx context.Context, cfg config.Config, stateDir string) (*stack, error) {
	models, err := wandersim.LoadCatalogue(assets.FS())
	if err != nil {
		return nil, err
	}
	secrets, err := commands.LoadSecrets(assets.FS())
	if err != nil {
		return nil, err
	}
	be, err := backendFor(cfg.API.Provider)
	if err != nil {
		return nil, err
	}
	shells, err := tools.LoadShells(assets.FS())
	if err != nil {
		return nil, err
	}
	bk, err := newBrowserKit(cfg.Browser, stateDir)
	if err != nil {
		return nil, err
	}
	clock, ids := ports.SystemClock{}, ports.RandomIDs{}
	tr := &lazyTransport{cfg: cfg.Transport, stateDir: stateDir}
	keys := newKeys(cfg, stateDir)
	gate := upstream.NewAdaptive(upstream.GateOptionsFrom(cfg.API, clock))
	provider, err := be.provider(providerDeps{cfg: cfg, catalogue: models, transport: tr, keys: keys, gate: gate, ids: ids})
	if err != nil {
		return nil, err
	}
	store, err := diskstore.Open(diskstore.Options{
		Dir: filepath.Join(stateDir, sessionsDir), Clock: clock, PreviewLength: cfg.State.PreviewLength,
	})
	if err != nil {
		return nil, err
	}
	events := bus.New[domain.Event]()
	// Every event an agent publishes is a heartbeat for its lease.
	beats, err := events.Subscribe(cfg.Bus.SubscriberBuffer, nil)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	live := liveness.New(liveness.OptionsFrom(cfg.Liveness, clock, events))
	live.Follow(beats.C())
	m := meter.New()
	browserProc := obscura.New(bk.options(m))
	// The journal keeps recent events for read_events, without the
	// token-by-token stream.
	recent, err := events.Subscribe(cfg.Bus.SubscriberBuffer, func(e domain.Event) bool {
		_, stream := e.(domain.AgentStreamed)
		return !stream
	})
	if err != nil {
		live.Close()
		_ = store.Close()
		return nil, err
	}
	jour := journal.New(cfg.Introspection.EventHistory)
	jour.Follow(recent.C())
	// The roster keeps every agent's live state for /agents, from the
	// first event on, so switching agents never refetches.
	everything, err := events.Subscribe(cfg.Bus.SubscriberBuffer, nil)
	if err != nil {
		jour.Close()
		live.Close()
		_ = store.Close()
		return nil, err
	}
	agents := roster.New(roster.OptionsFrom(cfg.Roster))
	agents.Follow(everything.C())
	return &stack{
		cfg: cfg, models: models, clock: clock, ids: ids, store: store, backend: be,
		provider:   provider,
		modelsWith: modelsWith(cfg, models, tr, gate),
		transport:  tr,
		gate:       gate,
		keys:       keys,
		events:     events,
		meter:      m,
		gov:        governor.New(ctx, cfg.Runtime, nil),
		live:       live,
		obscura:    browserProc,
		browsing:   newBrowserState(bk),
		procs:      newProcs(cfg.Processes, secrets, clock),
		browser: cdp.New(obscuraSource{browserProc}, cdp.Options{
			MaxMessage: int64(cfg.Browser.MaxMessage), ConsoleBuffer: cfg.Browser.ConsoleBuffer,
			NetworkBuffer: cfg.Browser.NetworkBuffer, Handles: m,
		}),
		journal: jour,
		changes: executor.NewChanges(),
		mail:    mailbox.New(mailbox.OptionsFrom(cfg.Mailbox, clock)),
		roster:  agents,
		pages:   tui.NewPageFeed(cfg.UI.Page.Pending),
		host:    shells.HostFor(cfg.Tools, runtime.GOOS),
	}, nil
}

// close releases everything, waiting for workers to stop.
func (r *stack) close() {
	r.live.Close()
	_ = r.browser.Close()
	_ = r.obscura.Close()
	r.journal.Close()
	r.roster.Close()
	r.gov.Close()
	_ = r.transport.Close()
	r.events.Close()
	_ = r.store.Close()
}

// model returns the catalogue entry for id, or the first model when id
// is empty.
func (r *stack) model(id domain.ModelID) (domain.Model, error) {
	if id == "" && len(r.models) > 0 {
		return r.models[0], nil
	}
	i := slices.IndexFunc(r.models, func(m domain.Model) bool { return m.ID == id })
	if i < 0 {
		return domain.Model{}, fmt.Errorf("%w: %q", ErrUnknownModel, id)
	}
	return r.models[i], nil
}

// startSession opens a new session on model.
func (r *stack) startSession(ctx context.Context, model domain.ModelID) (*session.Session, error) {
	return session.Start(ctx, r.cfg, r.sessionDeps(), model)
}

// resumeSession reopens a stored session.
func (r *stack) resumeSession(ctx context.Context, id domain.SessionID) (*session.Session, error) {
	return session.Resume(ctx, r.cfg, r.sessionDeps(), id)
}

func (r *stack) sessionDeps() session.Deps {
	return session.Deps{Store: r.store, Meter: r.meter, Events: r.events, Clock: r.clock, IDs: r.ids}
}

// obscuraSource hands the CDP client the shared obscura's endpoint.
type obscuraSource struct{ m *obscura.Manager }

// Acquire implements cdp.Source.
func (s obscuraSource) Acquire(ctx context.Context) (cdp.Endpoint, func(), error) {
	ep, release, err := s.m.Acquire(ctx)
	if err != nil {
		return cdp.Endpoint{}, nil, err
	}
	return cdp.Endpoint{URL: ep.URL(), Token: ep.Token, Generation: ep.Generation}, release, nil
}

// newProcs is the registry of commands the agents start, with secrets
// in their command lines masked.
func newProcs(cfg config.Processes, secrets commands.Secrets, clock ports.Clock) *procs.Registry {
	o := procs.OptionsFrom(cfg)
	o.Mask, o.Now = secrets.Mask, clock.Now
	return procs.New(o)
}
