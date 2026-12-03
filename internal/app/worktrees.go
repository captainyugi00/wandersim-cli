package app

import (
	"context"
	"os"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// newWorktrees builds the agent worktree manager for the repository
// around workspace. Its close applies the cleanup policy, so worktrees
// with nothing to review do not outlive the shell.
func newWorktrees(ctx context.Context, cfg config.Config, rt *stack, d dirs) (*worktree.Manager, func()) {
	// Only "~" paths need home; without one they resolve from the root.
	home, _ := os.UserHomeDir()
	m := worktree.New(worktree.Options{
		Repo: d.Workspace, Dir: cfg.Worktree.ResolveDir(home, d.State),
		Session: domain.NewID[domain.SessionID](rt.ids.NewID()), Config: cfg.Worktree,
		Slots: rt.gov, Clock: rt.clock, Events: rt.events, Handles: rt.meter.Handle,
	})
	// Each git command is bounded by worktree.git_timeout, and shutdown
	// must not be cut short by the context that ended the shell.
	return m, func() { _ = m.Close(context.WithoutCancel(ctx)) }
}
