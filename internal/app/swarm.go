package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/diskstore"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/router"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// swarmDir is where step agents' transcripts live under the state
// directory, apart from the sessions /resume lists.
const swarmDir = "swarm"

// fanout publishes each event to every publisher.
type fanout []interface{ Publish(domain.Event) int }

func (f fanout) Publish(e domain.Event) int {
	n := 0
	for _, p := range f {
		n += p.Publish(e)
	}
	return n
}

// swarm is what a shell needs to run plans: step agents, verifiers and
// the executor's copy.
type swarm struct {
	rt     *stack
	store  *diskstore.Store
	suite  *verify.Suite
	text   executor.Text
	agents stepAgents
	// spaces gives runs and writing agents worktrees; nil shares the
	// workspace. writers are the categories that get one.
	spaces  executor.Workspaces
	writers []plan.Category
}

// stepAgents spawns step agents: each a conversation in a session of
// its own in the swarm store, with the tools tools returns for the
// directory it works in (coding and self tools, as the main agent has),
// passed through guard when set, and, when manual is set, its own
// runtime manual as the system prompt. Like the main agent, each starts
// from the built-in prompt and the user's, and, when env is set, reads
// the environment of the directory it works in.
type stepAgents struct {
	rt    *stack
	store *diskstore.Store
	tools func(dir string) (*tools.Set, func(), error)
	// may says whether an agent may start agents itself (swarm.nesting);
	// nil means none may. The others do not get the spawn tools.
	may      func(domain.AgentID) bool
	guard    func(chat.Tools, domain.AgentID) chat.Tools
	manual   func(domain.AgentID) (string, error)
	settings func() chat.Settings
	prompts  chat.Prompts
	env      func(dir string) func(context.Context, domain.ModelID) string
}

// Spawn implements executor.Spawner.
func (s stepAgents) Spawn(ctx context.Context, id domain.AgentID, _ plan.Step, dir string) (executor.Agent, error) {
	set := s.settings()
	if s.manual != nil {
		guide, err := s.manual(id)
		if err != nil {
			return nil, err
		}
		set.System = guide
	}
	toolset, release, err := s.tools(dir)
	if err != nil {
		return nil, err
	}
	deps := s.rt.sessionDeps()
	deps.Store = s.store
	sess, err := session.Start(ctx, s.rt.cfg, deps, set.Model.ID)
	if err != nil {
		release()
		return nil, err
	}
	// The agent's mailbox lives as long as it does: peers and the user
	// can write to it until the step ends.
	box, err := s.rt.mail.Open(id)
	if err != nil {
		sess.Close()
		release()
		return nil, err
	}
	agentTools := toolset.In(sess.ID(), id)
	if s.guard != nil {
		agentTools = s.guard(agentTools, id)
	}
	// Hidden outside the gate: a call to a hidden tool fails as unknown
	// at once instead of asking the user about it.
	agentTools = spawnable(agentTools, id, s.may)
	conv := &chat.Conversation{
		Session: sess, Provider: s.rt.provider, Agent: id, Events: s.rt.events, Clock: s.rt.clock, IDs: s.rt.ids,
		Prompts: s.prompts, Tools: agentTools, Inbox: box,
	}
	if s.env != nil {
		conv.Env = s.env(dir)
	}
	done := func() {
		box.Close()
		sess.Close()
		release()
	}
	return &executor.Conversation{Conv: conv, Settings: set, Done: done}, nil
}

// spawnable is t for agent, without the spawn tools unless may lets
// agent start agents.
func spawnable(t chat.Tools, agent domain.AgentID, may func(domain.AgentID) bool) chat.Tools {
	if may != nil && may(agent) {
		return t
	}
	return tools.Hide(t, tools.Spawning)
}

// newSwarm wires the swarm over rt. Command verifiers run in workspace,
// or the agent's worktree, through their own shell tool; file checks go
// through ws. With trees, runs and writing agents get worktrees.
func newSwarm(rt *stack, stateDir, workspace string, ws verify.Stater, trees *agentTrees, agents stepAgents) (*swarm, error) {
	writers := make([]plan.Category, 0, len(rt.cfg.Swarm.Worktrees))
	for _, name := range rt.cfg.Swarm.Worktrees {
		c, err := plan.ParseCategory(name)
		if err != nil {
			return nil, fmt.Errorf("swarm.worktrees: %w", err)
		}
		writers = append(writers, c)
	}
	store, err := diskstore.Open(diskstore.Options{
		Dir: filepath.Join(stateDir, swarmDir), Clock: rt.clock, PreviewLength: rt.cfg.State.PreviewLength,
	})
	if err != nil {
		return nil, err
	}
	sw, err := buildSwarm(rt, workspace, ws, store)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	agents.rt, agents.store = rt, store
	sw.agents, sw.writers = agents, writers
	if trees != nil {
		sw.spaces = runSpaces{trees.Manager}
	}
	return sw, nil
}

func buildSwarm(rt *stack, workspace string, ws verify.Stater, store *diskstore.Store) (*swarm, error) {
	defaults, err := verify.LoadDefaults(assets.FS())
	if err != nil {
		return nil, err
	}
	runner := verify.ShellRunner(func(dir string) tools.Tool {
		if dir == "" {
			dir = workspace
		}
		return tools.Shell(dir, rt.gov, rt.cfg.Tools, rt.procs, rt.host)
	})
	suite, err := verify.NewSuite(defaults, append(verify.Commands(rt.cfg.Swarm.Verify, runner),
		verify.FileExists(ws), verify.DiffScope())...)
	if err != nil {
		return nil, err
	}
	text, err := executor.LoadText(assets.FS())
	if err != nil {
		return nil, err
	}
	return &swarm{rt: rt, store: store, suite: suite, text: text}, nil
}

// labelled returns an executor running one run for session, publishing
// to events (the run's publisher: the bus and the turn's progress), or
// to the bus alone when events is nil. An empty run mints one. label,
// which its commits name, is the run's label; empty names them by the
// run's ID.
func (s *swarm) labelled(session domain.SessionID, run domain.RunID, label string, events router.Publisher) *executor.Executor {
	if events == nil {
		events = s.rt.events
	}
	return executor.New(executor.Options{
		Spawner: s.agents, Verifier: s.suite, Pool: s.rt.gov, Slots: s.rt.gov, Changes: s.rt.changes, Leases: s.rt.live,
		Workspaces: s.spaces, Writers: s.writers,
		Events: events, Clock: s.rt.clock, IDs: s.rt.ids, Text: s.text, Session: session, Run: run, Label: label,
		SubjectRunes: s.rt.cfg.Swarm.CommitSubject,
		RetryBudget:  s.rt.cfg.Swarm.RetryBudget, MaxAlive: s.rt.cfg.Swarm.MaxAgents,
		Cooldown: s.rt.cfg.Swarm.StepCooldown.Std(), OnStepFailure: s.rt.cfg.Swarm.OnStepFailure,
	})
}

// close releases the swarm store.
func (s *swarm) close() { _ = s.store.Close() }

// newRouter runs the shell's turns on single and the swarms the model
// asks for through the spawn tools: planned by planner, put to asker
// when swarm.ask_first is set, run on sw under mgr. Swarm events carry
// session()'s ID. A prompt runs only while ready returns nil: without an
// API key it fails before anything starts. A background run's report is
// posted to its caller's mailbox. Runs that change files land: their
// branches are remembered for /merge, and a followed run's is settled
// by swarm.apply, asking through offers.
func newRouter(
	cfg config.Config, sw *swarm, planner plan.Planner, mgr *runs.Manager, session func() domain.SessionID, single router.Single, asker consent.Asker,
	ready func(context.Context) error, land router.Lander, offers consent.Offerer,
) (*router.Router, error) {
	text, err := router.LoadText(assets.FS())
	if err != nil {
		return nil, err
	}
	return &router.Router{
		Planner: planner, Asker: asker, AskFirst: cfg.Swarm.AskFirst, Validate: sw.suite.Validate,
		Run: func(ctx context.Context, p plan.Plan, run domain.RunID, events router.Publisher) (executor.Result, error) {
			label := ""
			if r, ok := mgr.Get(run); ok {
				label = r.Label
			}
			return sw.labelled(session(), run, label, events).Run(ctx, p)
		},
		Runs: mgr, Session: session, Single: single, Text: text, Ready: ready,
		MaxAgents: cfg.Swarm.MaxAgents, Nesting: cfg.Swarm.Nesting, AnswerRunes: cfg.Swarm.AnswerRunes,
		Deliver: sw.rt.mail.Post, MaxLetter: int(cfg.Mailbox.MaxLetter),
		Land: land, Apply: cfg.Swarm.Apply, Offerer: offers,
		// The main agent's runs go on beside the conversation; step
		// agents allowed to spawn follow theirs.
		Detach:      func(caller domain.AgentID) bool { return caller == mainAgent },
		WaitTimeout: cfg.Swarm.WaitTimeout.Std(),
	}, nil
}

// spawnHost lets the toolsets, built before the router, start swarms
// through it once it exists.
type spawnHost struct{ r atomic.Pointer[router.Router] }

// errNoRouter is a spawn before the router is wired.
var errNoRouter = errors.New("app: swarms are not wired yet")

// Spawn implements tools.Spawner.
func (h *spawnHost) Spawn(ctx context.Context, req tools.SpawnRequest) (string, error) {
	r := h.r.Load()
	if r == nil {
		return "", errNoRouter
	}
	return r.Spawn(ctx, req)
}

// Wait implements tools.Spawner.
func (h *spawnHost) Wait(ctx context.Context, req tools.WaitRequest) (string, error) {
	r := h.r.Load()
	if r == nil {
		return "", errNoRouter
	}
	return r.Wait(ctx, req)
}

// MaySpawn reports whether agent may start agents (swarm.nesting).
func (h *spawnHost) MaySpawn(agent domain.AgentID) bool {
	r := h.r.Load()
	return r != nil && r.MaySpawn(agent)
}

// newRuns returns the session's run manager: at most swarm.max_runs
// swarms at once, labelled by the rules in runs.json, announced on the
// bus.
func newRuns(cfg config.Swarm, rt *stack) (*runs.Manager, error) {
	labels, err := runs.LoadLabels(assets.FS())
	if err != nil {
		return nil, err
	}
	return runs.New(runs.Options{Max: cfg.MaxRuns, Events: rt.events, Clock: rt.clock, IDs: rt.ids, Labels: labels}), nil
}

// heldAsker asks for permission with the asking agent's liveness lease
// held, so waiting on the user never gets a step agent reaped.
type heldAsker struct{ permission.Asker }

func (a heldAsker) Ask(ctx context.Context, r permission.Request) (domain.Decision, error) {
	release := liveness.Hold(ctx)
	defer release()
	return a.Asker.Ask(ctx, r)
}

// plannerDeps are what a planner is built from: the stack's provider
// (gate, retries) and model slots, the swarm's plan check, the model and
// effort to plan with, and where planning usage is metered.
type plannerDeps struct {
	cfg      config.Config
	provider ports.Provider
	gov      *governor.Governor
	check    func(plan.Plan) error
	call     func() plan.Call
	spend    func(domain.Usage)
}

// modelPlanner plans with the model through the stack's provider, so the
// account-wide gate, retries and metering apply to planning calls too.
func modelPlanner(d plannerDeps) (plan.Planner, error) {
	prompts, err := plan.LoadPrompts(assets.FS())
	if err != nil {
		return nil, err
	}
	s := d.cfg.Swarm
	o := plan.ModelOptions{
		Provider: d.provider, Call: d.call, Prompts: prompts, Check: d.check, Spend: d.spend,
		Limits: plan.Limits{MaxAgents: s.MaxAgents, Proposed: s.Planner.Proposed, MaxSteps: s.MaxSteps, Attempts: s.Planner.Attempts},
	}
	if d.gov != nil {
		o.Slot = func(ctx context.Context) (func(), error) {
			release, err := d.gov.Acquire(ctx, governor.ClassModel, 1)
			return release, err
		}
	}
	return plan.NewModel(o)
}

// swarmSettings are step agents' settings: the main agent's model,
// effort and user prompt, without its goal, which each step's brief
// replaces.
func swarmSettings(s chat.Settings, cfg config.Swarm) chat.Settings {
	s.Goal = ""
	s.MaxSteps = cfg.MaxSteps
	return s
}
