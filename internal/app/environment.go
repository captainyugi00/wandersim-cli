package app

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/manual"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// detachedHead is what git names the branch of a detached checkout.
const detachedHead = "HEAD"

// environment renders the environment block of every agent's system
// prompt: the OS, the shell the shell tool runs, the directory the
// agent works in, its git state, today's date, the model and whether it
// can browse. A
// conversation reads it once per turn. Nothing here runs git: the
// branch and status come from the diff tracker, which keeps them
// current as files change, so a turn costs a lock and a template.
type environment struct {
	tmpl      manual.Env
	host      tools.Host
	goos      string
	arch      string
	clock     ports.Clock
	trees     *agentTrees
	workspace string
	// browser says whether obscura is installed; nil means it is not.
	browser func() manual.Browser
	// notRepo remembers that the workspace is outside a repository, so
	// later turns do not ask git again.
	notRepo atomic.Bool
}

// newEnvironment builds the environment of agents on this machine, for
// the workspace and the worktrees in trees (nil means no git).
func newEnvironment(ctx context.Context, rt *stack, trees *agentTrees, workspace string) (*environment, error) {
	tmpl, err := manual.LoadEnv(assets.FS())
	if err != nil {
		return nil, err
	}
	e := &environment{
		tmpl: tmpl, host: rt.host, goos: runtime.GOOS, arch: runtime.GOARCH,
		clock: rt.clock, trees: trees, workspace: workspace,
	}
	if rt.browsing != nil {
		e.browser = rt.browsing.facts
	}
	// Render once now, so a broken template fails at startup, not in a
	// turn.
	if _, err := e.tmpl.Render(e.facts(ctx, "", "")); err != nil {
		return nil, err
	}
	return e, nil
}

// at returns the environment of an agent working in dir, the workspace
// when empty, as chat.Conversation.Env wants it.
func (e *environment) at(dir string) func(ctx context.Context, model domain.ModelID) string {
	return func(ctx context.Context, model domain.ModelID) string {
		// The template rendered at startup with the same fields, so it
		// cannot fail here; an empty block is the safe answer if it did.
		out, _ := e.tmpl.Render(e.facts(ctx, dir, model))
		return out
	}
}

// facts gathers the environment of an agent in dir running model.
func (e *environment) facts(ctx context.Context, dir string, model domain.ModelID) manual.Facts {
	if dir == "" {
		dir = e.workspace
	}
	f := manual.Facts{
		OS: e.goos, Arch: e.arch,
		Shell: e.host.Line(), ShellName: e.host.Family.Name, Syntax: e.host.Family.Syntax,
		Workspace: dir, Git: e.git(ctx, dir), Today: e.clock.Now(), Model: model,
	}
	if e.browser != nil {
		f.Browser = e.browser()
	}
	return f
}

// git describes the checkout dir is in: an agent's worktree when dir is
// one, else the workspace.
func (e *environment) git(ctx context.Context, dir string) manual.Git {
	if e.trees == nil || e.notRepo.Load() {
		return manual.Git{}
	}
	var space *worktree.Target
	for _, t := range e.trees.diffs.Targets() {
		if t.ID != worktree.WorkspaceID && filepath.Clean(t.Path) == filepath.Clean(dir) {
			return gitOf(t)
		}
		if t.ID == worktree.WorkspaceID {
			space = &t
		}
	}
	if space != nil {
		return gitOf(*space)
	}
	// The tracker has not read the workspace yet: say whether it is a
	// repository at all. Repo caches its answer.
	if _, err := e.trees.Repo(ctx); err != nil {
		if errors.Is(err, worktree.ErrNotRepo) && ctx.Err() == nil {
			e.notRepo.Store(true)
		}
		return manual.Git{}
	}
	return manual.Git{Repo: true}
}

// gitOf is the git state of a tracked checkout.
func gitOf(t worktree.Target) manual.Git {
	g := manual.Git{Repo: true, Branch: t.Branch, Known: !t.Updated.IsZero() && t.Err == nil, Dirty: len(t.Stat.Files) > 0}
	if g.Branch == detachedHead {
		g.Branch, g.Detached = "", true
	}
	return g
}
