package app

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/markdown"
	"github.com/captainyugi00/wandersim-cli/internal/brand/output"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/checkpoint"
	"github.com/captainyugi00/wandersim-cli/internal/mw/fsbroker"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/control"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/manual"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// mainAgent is the agent the user talks to directly.
const mainAgent domain.AgentID = "main"

// shell is a wired interactive session.
type shell struct {
	model *tui.Model
	rt    *stack
	// trees are the agents' git worktrees; the swarm executor creates
	// one per agent.
	trees *agentTrees
	// runner runs the shell's turns, as the prompt line does; runs are
	// its swarms.
	runner tui.Runner
	// reports are the main agent's detached runs' reports; Wake runs
	// its turn on them, as the shell does when it is idle.
	reports tui.Reports
	runs    *runs.Manager
	close   func()
	// browserReady offers browsing once setup installs obscura in the
	// background: the main agent's manual is rendered again.
	browserReady func()
}

// dirs are where a shell keeps state and where its agents work.
type dirs struct {
	State     string
	Workspace string
	// Settings is the user's settings file, which commands update.
	Settings string
	// Warnings are one-line notes from loading the settings, such as
	// removed settings that were ignored; the shell shows them first.
	Warnings []string
	// Trace is every effective setting with the layer it came from,
	// for /status.
	Trace []config.Traced
}

// newShell builds the shell model on a fresh stack and session.
func newShell(ctx context.Context, cfg config.Config, d dirs) (*shell, error) {
	rt, err := newStack(ctx, cfg, d.State)
	if err != nil {
		return nil, err
	}
	return shellOn(ctx, rt, cfg, d)
}

// shellOn builds the shell model on rt, which it owns from then on: it
// is closed with the shell, or at once if building fails.
func shellOn(ctx context.Context, rt *stack, cfg config.Config, d dirs) (_ *shell, err error) {
	cleanup := []func(){rt.close}
	closeAll := func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}
	defer func() {
		if err != nil {
			closeAll()
		}
	}()
	model, err := rt.model(cfg.Model.Default)
	if err != nil {
		return nil, err
	}
	sess, err := rt.startSession(ctx, model.ID)
	if err != nil {
		return nil, err
	}
	// The controller owns the session once it exists; /resume swaps it.
	var ctl *control.Controller
	cleanup = append(cleanup, func() {
		if ctl != nil {
			ctl.Close()
			return
		}
		sess.Close()
	})
	th, err := newThemes(cfg, config.File{Path: d.Settings})
	if err != nil {
		return nil, err
	}
	k, err := th.Kit(cfg.UI.Theme)
	if err != nil {
		return nil, err
	}
	text, err := tui.LoadText(assets.FS())
	if err != nil {
		return nil, err
	}
	keys, err := tui.LoadKeymap(assets.FS())
	if err != nil {
		return nil, err
	}
	outputs, err := tui.LoadOutputs(assets.FS())
	if err != nil {
		return nil, err
	}
	lexicon, err := markdown.LoadLexicon(assets.FS())
	if err != nil {
		return nil, err
	}
	hero, err := wordmark.Load(assets.FS())
	if err != nil {
		return nil, err
	}

	// Every tool call passes the session's permission gate, which asks
	// through the shell. The coding tools plug in here as Tools.
	prompts := tui.NewPrompts()
	cps := checkpoint.New(filepath.Join(d.State, checkpointDir), rt.clock)
	// The spawn tools reach the router once it is wired below.
	spawn := &spawnHost{}
	kit, err := newToolkit(cfg, rt, spawn)
	if err != nil {
		return nil, err
	}
	toolset, broker, err := kit.rooted(d.Workspace, cps)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { _ = broker.Close() })
	rew := &rewinder{cps: cps, broker: broker, clock: rt.clock}
	trees, closeTrees, err := newWorktrees(ctx, cfg, rt, d)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, closeTrees)
	builtin, err := chat.LoadPrompts(assets.FS())
	if err != nil {
		return nil, err
	}
	env, err := newEnvironment(ctx, rt, trees, d.Workspace)
	if err != nil {
		return nil, err
	}
	rules := permission.NewRuleSet(cfg.Permissions)
	perms := newPermissions(rules, config.File{Path: d.Settings}, toolset.For(mainAgent).Specs())
	// Step agents can write to the main agent too; their letters join
	// its next turn.
	mainBox, err := rt.mail.Open(mainAgent)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { mainBox.Close() })
	// Step agents share one permission gate per session, so "always"
	// covers the whole swarm; /resume binds a fresh one with the session.
	var swarmGate atomic.Pointer[permission.Gate]
	bind := func(sess *session.Session) control.Binding {
		gate := permission.NewGate(rules, prompts, rt.events, rt.clock, sess.ID())
		perms.bind(gate)
		swarmGate.Store(permission.NewGate(rules, heldAsker{prompts}, rt.events, rt.clock, sess.ID()))
		cps.Bind(sess.ID())
		conv := &chat.Conversation{
			Session: sess, Provider: rt.provider, Agent: mainAgent, Events: rt.events, Clock: rt.clock, IDs: rt.ids,
			Prompts: builtin, Tools: rt.browsing.visible(permission.Guard(toolset.Consenting(sess.ID(), mainAgent, gate), gate, mainAgent)),
			Inbox: mainBox, Env: env.at(""),
		}
		return control.Binding{ID: sess.ID(), Conv: conv, Store: sess, Close: sess.Close}
	}
	open := func(ctx context.Context, id domain.SessionID) (control.Binding, ports.SessionMeta, []domain.Message, error) {
		s, err := rt.resumeSession(ctx, id)
		if err != nil {
			return control.Binding{}, ports.SessionMeta{}, nil, err
		}
		meta, msgs, err := s.Transcript(ctx)
		if err != nil {
			s.Close()
			return control.Binding{}, ports.SessionMeta{}, nil, err
		}
		return bind(s), meta, msgs, nil
	}
	book, err := newBook(ctx, cfg, d)
	if err != nil {
		return nil, err
	}
	settings := chat.Settings{Model: model, Effort: cfg.Model.Effort, MaxSteps: cfg.Swarm.MaxSteps}
	ctl = control.New(bind(sess), rt.gov, rt.models, settings, control.Options{
		AutoCompactAt: float64(cfg.Context.AutoCompactAt), CompactPrompt: builtin.Compact, BtwPrompt: builtin.Btw, Open: open,
		Restore: rew.restore, Prompt: book.System,
	})
	facts := statusFacts{
		workspace: d.Workspace, trees: trees, roster: rt.roster, procs: rt.procs, backend: apiBackend{mode: cfg.API.Provider, keys: rt.keys},
		asks: cfg.Permissions.Ask, theme: th.Theme,
	}
	info := func() tui.Info {
		snap := rt.meter.Snapshot()
		set := ctl.Settings()
		in := tui.Info{
			Model: string(set.Model.ID), Session: ctl.Name(), Goal: set.Goal, Effort: set.Effort, Usage: snap.Usage, Cost: snap.Cost,
			Context: ctl.ContextUsed(), NoKey: noKey(ctx, cfg.API.Provider, rt.keys),
		}
		facts.fill(&in)
		return in
	}
	rew.ctl = ctl
	up := &updateRun{u: newUpdates(cfg, d.State), gov: rt.gov}
	// /model marks its list unverified while no key lets it ask the API.
	unverified := func() bool { return noKey(ctx, cfg.API.Provider, rt.keys) }
	// Finished runs' branches land here: /merge and the offer card apply
	// them. The run manager joins once it is built below.
	commits, err := executor.LoadText(assets.FS())
	if err != nil {
		return nil, err
	}
	land, err := newLanding(cfg, trees, nil, commits.Commit)
	if err != nil {
		return nil, err
	}
	// /world, /workflows and the world panel above the prompt draw the
	// same worlds.
	worlds, err := newWorldHost(cfg, rt.events)
	if err != nil {
		return nil, err
	}
	cmds, err := newCommands(cfg, rt, ctl, th, perms, rew, up, trees, promptHost{Book: book, ctl: ctl}, gatedStatus{traced(d.Trace), rt.gate}, keys, text.Working, unverified, land, worlds)
	if err != nil {
		return nil, err
	}
	// Every agent starts with the runtime manual, generated from the
	// registries just built and the tools it is offered: without obscura,
	// no browser tools and no browsing section. It is rendered again when
	// setup installs obscura in the background.
	mainManual := func() (string, error) {
		return runtimeManual(cfg, mainAgent, rt.browsing.visible(toolset.For(mainAgent)).Specs(), cmds.Specs())
	}
	guide, err := mainManual()
	if err != nil {
		return nil, err
	}
	ctl.SetSystem(guide)
	browserReady := func() {
		if guide, err := mainManual(); err == nil {
			ctl.SetSystem(guide)
		}
	}
	// The model starts swarms with the spawn tools. Step agents get the
	// session's swarm gate, their own manual, the spawn tools only while
	// swarm.nesting allows, and, when they write, tools rooted in a
	// worktree of their own.
	sw, err := newSwarm(rt, d.State, d.Workspace, broker, trees, stepAgents{
		tools: kit.at(toolset),
		may:   spawn.MaySpawn,
		guard: func(t chat.Tools, id domain.AgentID) chat.Tools {
			return rt.browsing.visible(permission.Guard(t, swarmGate.Load(), id))
		},
		manual: func(id domain.AgentID) (string, error) {
			return runtimeManual(cfg, id, rt.browsing.visible(spawnable(toolset.For(id), id, spawn.MaySpawn)).Specs(), cmds.Specs())
		},
		settings: func() chat.Settings { return swarmSettings(ctl.Settings(), cfg.Swarm) },
		prompts:  builtin,
		env:      env.at,
	})
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, sw.close)
	// Runs outlive the turns that start them (a turn can send its swarm
	// to the background); they are cancelled and joined before the
	// swarm, worktrees and stack close.
	mgr, err := newRuns(cfg.Swarm, rt)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, mgr.Close)
	land.runs = mgr
	// The key is checked before every prompt, so one saved by /login
	// works from the next turn and a turn without one fails at once.
	ready := func(ctx context.Context) error { return upstream.Ready(ctx, cfg.API.Provider, rt.keys) }
	planner, err := rt.backend.planner(plannerDeps{
		cfg: cfg, provider: rt.provider, gov: rt.gov, check: sw.suite.Validate, spend: ctl.Spend,
		call: func() plan.Call {
			s := ctl.Settings()
			return plan.Call{Model: s.Model.ID, Effort: s.Effort}
		},
	})
	if err != nil {
		return nil, err
	}
	route, err := newRouter(cfg, sw, planner, mgr, ctl.ID, ctl, prompts, ready, land, prompts)
	if err != nil {
		return nil, err
	}
	spawn.r.Store(route)
	dock, stopDock := newDockSource(rt.roster, rt.procs, rt.clock, cfg.UI.Dock)
	cleanup = append(cleanup, stopDock)
	m := tui.New(tui.Options{
		Dock: dock, Commands: cmds, Kit: k, UI: cfg.UI, Keys: keys, Text: text, Outputs: outputs, Links: cfg.Auth.Links, KeyEnv: cfg.API.KeyEnv,
		World:   &liveSwarms{h: &workflowsHost{worlds: worlds, live: rt.roster, events: rt.events, clock: rt.clock}},
		Reports: route, WakeOnReport: cfg.Swarm.WakeOnReport,
		Runner: route, Info: info, Context: ctx, Prompts: prompts, Pages: rt.pages,
		Editor:   editor(cfg.Prompts, os.Getenv),
		Markdown: markdown.New(lexicon, cfg.UI.TabWidth),
		Warnings: d.Warnings,
		Hero: func() *wordmark.Hero {
			return wordmark.New(hero, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))) //nolint:gosec // visual noise, not a secret
		},
	})
	return &shell{model: m, rt: rt, trees: trees, runner: route, reports: route, runs: mgr, close: closeAll, browserReady: browserReady}, nil
}

// newTools builds the coding toolset over a broker rooted at workspace
// that checkpoints every change into cps.
func newTools(cfg config.Config, rt *stack, workspace string, cps *checkpoint.Store) (*tools.Set, *fsbroker.Broker, error) {
	kit, err := newToolkit(cfg, rt, &spawnHost{})
	if err != nil {
		return nil, nil, err
	}
	return kit.rooted(workspace, cps)
}

// toolkit builds coding toolsets: the catalogue and the tools every
// set shares (self, browser and spawn tools), plus file and shell tools
// rooted where an agent works.
type toolkit struct {
	cfg    config.Config
	rt     *stack
	cat    tools.Catalogue
	shared []tools.Tool
}

func newToolkit(cfg config.Config, rt *stack, spawn tools.Spawner) (*toolkit, error) {
	cat, err := tools.LoadCatalogue(assets.FS())
	if err != nil {
		return nil, err
	}
	self := tools.Self(tools.Runtime{
		Slots: rt.gov, Agents: rt.live, Governor: rt.gov, Meter: rt.meter, Journal: rt.journal,
		Events: rt.events, Clock: rt.clock, Limits: cfg.Introspection, Mail: rt.mail,
	})
	scripts, err := tools.LoadBrowserScripts(assets.FS())
	if err != nil {
		return nil, err
	}
	safety, err := tools.LoadBrowserSafety(assets.FS())
	if err != nil {
		return nil, err
	}
	browser := tools.Browser(tools.BrowserOptions{Browser: rt.browser, Slots: rt.gov, Scripts: scripts, Safety: safety, Config: cfg.Browser, Pages: rt.pages})
	shared := append(append(self, browser...), tools.Spawn(spawn)...)
	return &toolkit{cfg: cfg, rt: rt, cat: cat, shared: shared}, nil
}

// rooted returns a toolset whose file broker and shell work in dir; the
// broker checkpoints changes into cps when it is not nil.
func (k *toolkit) rooted(dir string, cps fsbroker.Checkpointer) (*tools.Set, *fsbroker.Broker, error) {
	br, err := fsbroker.Open(fsbroker.Options{
		Root: dir, MaxReadSize: int64(k.cfg.Files.MaxReadSize), LockStripes: k.cfg.Files.WriteLockStripes,
		Rationer: k.rt.gov, Events: fanout{k.rt.events, k.rt.changes}, Clock: k.rt.clock, Checkpoint: cps,
	})
	if err != nil {
		return nil, nil, err
	}
	all := append(append(tools.Files(br, k.cfg.Tools), tools.Shell(dir, k.rt.gov, k.cfg.Tools, k.rt.procs, k.rt.host)), k.shared...)
	set, err := tools.NewSet(k.cat, all...)
	if err != nil {
		_ = br.Close()
		return nil, nil, err
	}
	return set, br, nil
}

// at returns where step agents get their tools: shared, over the
// workspace, when dir is empty; otherwise a set rooted at dir (a
// worktree, whose branch is its history, so nothing is checkpointed),
// released when the agent closes.
func (k *toolkit) at(shared *tools.Set) func(dir string) (*tools.Set, func(), error) {
	return func(dir string) (*tools.Set, func(), error) {
		if dir == "" {
			return shared, func() {}, nil
		}
		set, br, err := k.rooted(dir, nil)
		if err != nil {
			return nil, nil, err
		}
		return set, func() { _ = br.Close() }, nil
	}
}

// newCommands registers the slash commands. Each command issue adds its
// implementation here and its entry in assets/data/commands.json.
func newCommands(
	cfg config.Config, rt *stack, ctl *control.Controller, th *themes, perms *permissions, rew *rewinder,
	up commands.UpdateHost, trees *agentTrees, prompts promptHost, status commands.StatusHost, keys tui.Keymap, working kit.WorkingText,
	unverified func() bool, merge commands.MergeHost, worlds *worldHost,
) (*commands.Set, error) {
	swarmsKey := strings.Join(keys.ViewKeys(commands.ViewSwarms), "/")
	cat, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		return nil, err
	}
	settings, err := commands.LoadSettings(assets.FS())
	if err != nil {
		return nil, err
	}
	secrets, err := commands.LoadSecrets(assets.FS())
	if err != nil {
		return nil, err
	}
	agents := agentsHost{Roster: rt.roster, mail: rt.mail, trees: trees}
	flows := &workflowsHost{worlds: worlds, live: rt.roster, events: rt.events, clock: rt.clock, agents: agents}
	agentsLayout := commands.AgentsLayout{
		Rows: cfg.UI.PickerRows, FocusRows: cfg.UI.DiffRows, OutputRows: cfg.UI.Output.PreviewLines,
		Output: output.Options{TabWidth: cfg.UI.TabWidth, MaxLineRunes: cfg.UI.Output.MaxLineRunes},
		Working: commands.WorkingLine{
			Text: working, Motion: tui.WorkingMotion(cfg.UI), Effort: ctl.Effort,
		},
	}
	panel := commands.Panel{Width: cfg.UI.PanelWidth, BarWidth: cfg.UI.MeterBarWidth, Refresh: cfg.UI.MeterRefresh.Std()}
	var set *commands.Set
	set, err = commands.NewSet(cat,
		commands.Help(func() []commands.Spec { return set.Specs() }),
		commands.Model(ctl, commands.Picker{Rows: cfg.UI.PickerRows, BarWidth: cfg.UI.PriceBarWidth}, unverified),
		commands.Effort(ctl),
		commands.Color(th),
		commands.Rename(ctl),
		commands.Clear(ctl),
		commands.Compact(ctl),
		commands.Btw(ctl),
		commands.Goal(ctl),
		commands.Permissions(perms),
		commands.Rewind(rew, cfg.UI.PickerRows),
		commands.Diff(&diffHost{trees: trees}, commands.DiffLayout{
			Rows: cfg.UI.PickerRows, DiffRows: cfg.UI.DiffRows, TabWidth: cfg.UI.TabWidth, BarWidth: cfg.UI.PriceBarWidth,
		}),
		commands.Prompts(prompts, promptBrowser(cfg)),
		commands.MCP(newMCPHost(th.settings)),
		commands.LoopCmd(commands.LoopLimits{
			MinInterval: cfg.Loop.MinInterval.Std(), SelfPacedGap: cfg.Loop.SelfPacedGap.Std(), MaxRuns: cfg.Loop.MaxRuns,
		}),
		commands.Resume(sessions{Controller: ctl, store: rt.store, clock: rt.clock}, cfg.UI.PickerRows),
		commands.Config(newSettingsHost(th.settings, rt.models), settings, panel),
		commands.Context(ctl, commands.Grid{Cols: cfg.UI.ContextGrid.Cols, Rows: cfg.UI.ContextGrid.Rows}),
		commands.Usage(meterReading{rt.meter, cfg.Runtime.MemoryBudget}, panel),
		commands.World(worlds, worlds.limits()),
		commands.Workflows(flows, flows.layout(cfg, swarmsKey)),
		commands.Agents(agents, agentsLayout),
		commands.Update(up, panel),
		commands.Login(rt.keys, rt.keyCheck(), account(cfg)),
		commands.Logout(rt.keys, account(cfg)),
		commands.Status(status, secrets, panel),
		commands.Kill(rt.procs, cfg.UI.PickerRows),
		commands.Merge(merge, cfg.UI.PickerRows),
	)
	worlds.focus = func(ctx context.Context, id domain.AgentID) commands.Outcome { return commands.Focus(ctx, set, id) }
	flows.focus = func(host commands.AgentsHost, id domain.AgentID) commands.Outcome {
		spec, _ := set.Spec(commands.AgentsName)
		return commands.FocusView(host, spec, agentsLayout, id)
	}
	return set, err
}

// runtimeManual renders agent's runtime manual from the toolset, the
// commands and the config. Swarm agents get theirs the same way.
func runtimeManual(cfg config.Config, agent domain.AgentID, specs []domain.ToolSpec, cmds []commands.Spec) (string, error) {
	m, err := manual.Load(assets.FS())
	if err != nil {
		return "", err
	}
	list := make([]manual.Command, 0, len(cmds))
	for _, c := range cmds {
		list = append(list, manual.Command{Usage: c.Usage(), Description: c.Description})
	}
	spawn := slices.ContainsFunc(specs, func(s domain.ToolSpec) bool { return tools.Spawning(s.Name) })
	browse := slices.ContainsFunc(specs, func(s domain.ToolSpec) bool { return tools.Browsing(s.Name) })
	return m.Render(manual.Data{Agent: agent, Tools: specs, Commands: list, Config: cfg, Spawn: spawn, Browser: browse})
}

// runShell runs the interactive shell until the user quits or ctx ends.
func runShell(parent context.Context, cfg config.Config, d dirs, stdio IO, u updates) error {
	// A signal ends the shell's context with a cause, so the work it
	// cancels says the shell closed rather than "context canceled".
	ctx, shut := context.WithCancelCause(context.WithoutCancel(parent))
	defer shut(nil)
	defer context.AfterFunc(parent, func() { shut(domain.ErrShutdown) })()
	sh, err := newShell(ctx, cfg, d)
	if err != nil {
		return err
	}
	defer sh.close()
	p := tea.NewProgram(sh.model,
		tea.WithContext(ctx), tea.WithInput(stdio.In), tea.WithOutput(stdio.Out), tea.WithFPS(cfg.UI.FPS))
	// Background work ends when the shell does, before the stack closes.
	bg, stopBg := context.WithCancel(ctx)
	defer stopBg()
	u.watch(bg, sh.rt.gov, p.Send)
	provisionInBackground(bg, cfg, newPyEnv(cfg.Transport, d.State), sh.rt.gov, p.Send, backgroundBrowser{
		kit: sh.rt.browsing.kit, state: sh.rt.browsing, tr: sh.rt.transport, maxRedirects: cfg.Update.MaxRedirects,
		ready: sh.browserReady,
	})
	_, err = p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		// Interrupted from outside (signal): a normal way to leave.
		return nil
	}
	return err
}

// meterReading adapts the meter to /usage.
type meterReading struct {
	m      *meter.Meter
	budget config.ByteSize
}

// Reading implements commands.UsageHost.
func (r meterReading) Reading() commands.Reading {
	s := r.m.Snapshot()
	return commands.Reading{
		Usage: s.Usage, Cost: s.Cost, Goroutines: int64(min(s.Goroutines, math.MaxInt64)),
		HeapBytes: s.HeapBytes, GoBytes: s.GoBytes, Handles: s.Handles, Budget: uint64(max(0, r.budget)),
	}
}

// sessions is /resume's host: the store lists sessions, the controller
// switches to one.
type sessions struct {
	*control.Controller
	store ports.SessionStore
	clock ports.Clock
}

// Sessions implements commands.ResumeHost.
func (s sessions) Sessions(ctx context.Context) ([]ports.SessionMeta, error) {
	return s.store.List(ctx)
}

// Now implements commands.ResumeHost.
func (s sessions) Now() time.Time { return s.clock.Now() }
