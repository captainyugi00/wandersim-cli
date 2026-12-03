package app

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/fsbroker"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/permission"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// mainAgent is the agent the user talks to directly.
const mainAgent domain.AgentID = "main"

// shell is a wired interactive session.
type shell struct {
	model *tui.Model
	rt    *stack
	close func()
}

// dirs are where a shell keeps state and where its agents work.
type dirs struct {
	State     string
	Workspace string
}

// newShell builds the shell model on a fresh stack and session.
func newShell(ctx context.Context, cfg config.Config, d dirs) (_ *shell, err error) {
	var cleanup []func()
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
	rt, err := newStack(ctx, cfg, d.State)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, rt.close)
	model, err := rt.model(cfg.Model.Default)
	if err != nil {
		return nil, err
	}
	sess, err := rt.startSession(ctx, model.ID)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, sess.Close)
	k, err := newKit(cfg)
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

	// Every tool call passes the session's permission gate, which asks
	// through the shell. The coding tools plug in here as Tools.
	prompts := tui.NewPrompts()
	gate := permission.NewGate(cfg.Permissions, prompts, rt.events, rt.clock, sess.ID())
	toolset, closeTools, err := newTools(cfg, rt, d.Workspace)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, closeTools)
	conv := &chat.Conversation{
		Session: sess, Provider: rt.provider, Agent: mainAgent, Events: rt.events, Clock: rt.clock, IDs: rt.ids,
		Tools: permission.Guard(toolset.For(mainAgent), gate, mainAgent),
	}
	settings := chat.Settings{Model: model, Effort: cfg.Model.Effort, MaxSteps: cfg.Swarm.MaxSteps}
	var lastInput atomic.Int64
	runner := tui.RunnerFunc(func(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
		return func(yield func(domain.Chunk, error) bool) {
			release, err := rt.gov.Acquire(ctx, governor.ClassModel, 1)
			if err != nil {
				yield(nil, err)
				return
			}
			defer release()
			for c, err := range conv.Send(ctx, settings, text) {
				if u, ok := c.(domain.UsageChunk); ok && u.Usage.InputTokens > 0 {
					lastInput.Store(u.Usage.InputTokens)
				}
				if !yield(c, err) {
					return
				}
			}
		}
	})
	info := func() tui.Info {
		snap := rt.meter.Snapshot()
		return tui.Info{
			Model: string(model.ID), Effort: settings.Effort, Usage: snap.Usage, Cost: snap.Cost,
			Context: float64(lastInput.Load()) / float64(max(1, model.ContextTokens)),
		}
	}
	cmds, err := newCommands()
	if err != nil {
		return nil, err
	}
	m := tui.New(tui.Options{Commands: cmds, Kit: k, UI: cfg.UI, Keys: keys, Text: text, Runner: runner, Info: info, Context: ctx, Prompts: prompts})
	return &shell{model: m, rt: rt, close: closeAll}, nil
}

// newTools builds the coding toolset over a broker rooted at workspace.
func newTools(cfg config.Config, rt *stack, workspace string) (*tools.Set, func(), error) {
	br, err := fsbroker.Open(fsbroker.Options{
		Root: workspace, MaxReadSize: int64(cfg.Files.MaxReadSize), LockStripes: cfg.Files.WriteLockStripes,
		Rationer: rt.gov, Events: rt.events, Clock: rt.clock,
	})
	if err != nil {
		return nil, nil, err
	}
	cat, err := tools.LoadCatalogue(assets.FS())
	if err != nil {
		_ = br.Close()
		return nil, nil, err
	}
	set, err := tools.NewSet(cat, append(tools.Files(br, cfg.Tools), tools.Shell(workspace, rt.gov, cfg.Tools))...)
	if err != nil {
		_ = br.Close()
		return nil, nil, err
	}
	return set, func() { _ = br.Close() }, nil
}

// newCommands registers the slash commands. Each command issue adds its
// implementation here and its entry in assets/data/commands.json.
func newCommands() (*commands.Set, error) {
	cat, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		return nil, err
	}
	var set *commands.Set
	set, err = commands.NewSet(cat,
		commands.Help(func() []commands.Spec { return set.Specs() }),
	)
	return set, err
}

// newKit builds the brand kit for the configured theme.
func newKit(cfg config.Config) (*kit.Kit, error) {
	themes, err := theme.Load(assets.FS(), theme.Dir, theme.Name(cfg.UI.Theme))
	if err != nil {
		return nil, err
	}
	reg, err := theme.NewRegistry(themes)
	if err != nil {
		return nil, err
	}
	th, ok := reg.Get(theme.Name(cfg.UI.Theme))
	if !ok {
		return nil, fmt.Errorf("app: unknown theme %q (have %v)", cfg.UI.Theme, reg.Keys())
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		return nil, err
	}
	return kit.New(th, sets.Pick(true)), nil
}

// runShell runs the interactive shell until the user quits or ctx ends.
func runShell(ctx context.Context, cfg config.Config, d dirs, stdio IO) error {
	sh, err := newShell(ctx, cfg, d)
	if err != nil {
		return err
	}
	defer sh.close()
	p := tea.NewProgram(sh.model,
		tea.WithContext(ctx), tea.WithInput(stdio.In), tea.WithOutput(stdio.Out), tea.WithFPS(cfg.UI.FPS))
	_, err = p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		// Interrupted from outside (signal): a normal way to leave.
		return nil
	}
	return err
}
