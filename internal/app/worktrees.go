package app

import (
	"context"
	"os"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// agentTrees are the agents' git worktrees and their live diffs.
type agentTrees struct {
	*worktree.Manager
	diffs *worktree.Tracker
}

// newWorktrees builds the agent worktree manager for the repository
// around workspace, and the tracker that keeps every diff live, the
// workspace's included. Its close stops the tracker and applies the
// cleanup policy, so worktrees with nothing to review do not outlive the
// shell.
func newWorktrees(ctx context.Context, cfg config.Config, rt *stack, d dirs) (*agentTrees, func(), error) {
	// Only "~" paths need home; without one they resolve from the root.
	home, _ := os.UserHomeDir()
	m := worktree.New(worktree.Options{
		Repo: d.Workspace, Dir: cfg.Worktree.ResolveDir(home, d.State),
		Session: domain.NewID[domain.SessionID](rt.ids.NewID()), Config: cfg.Worktree,
		Slots: rt.gov, Clock: rt.clock, Events: rt.events, Handles: rt.meter.Handle,
	})
	diffs := worktree.NewTracker(worktree.TrackerOptions{
		Trees: m, Events: rt.events, Config: cfg.Worktree, Buffer: cfg.Bus.SubscriberBuffer,
		Slots: rt.gov, Clock: rt.clock, Handles: rt.meter.Handle, Workspace: true,
	})
	if err := diffs.Start(ctx); err != nil {
		return nil, nil, err
	}
	// Each git command is bounded by worktree.git_timeout, and shutdown
	// must not be cut short by the context that ended the shell.
	return &agentTrees{Manager: m, diffs: diffs}, func() {
		diffs.Close()
		_ = m.Close(context.WithoutCancel(ctx))
	}, nil
}
