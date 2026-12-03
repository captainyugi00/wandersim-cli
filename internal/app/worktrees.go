package app

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
)

// diffHost is /diff's host: the tracker's live targets and the
// manager's orphans.
type diffHost struct {
	trees *agentTrees

	mu      sync.Mutex
	orphans map[domain.WorktreeID]worktree.Worktree
}

// Targets implements commands.DiffHost.
func (h *diffHost) Targets() []commands.DiffTarget {
	live := h.trees.diffs.Targets()
	out := make([]commands.DiffTarget, 0, len(live))
	for _, t := range live {
		dt := target(t.Worktree)
		dt.Workspace, dt.Stat, dt.Updated = t.ID == worktree.WorkspaceID, t.Stat, t.Updated
		if t.Err != nil {
			dt.Err = t.Err.Error()
		}
		out = append(out, dt)
	}
	return out
}

func target(wt worktree.Worktree) commands.DiffTarget {
	return commands.DiffTarget{ID: wt.ID, Owner: wt.Owner, Branch: wt.Branch, Status: wt.Status}
}

// Orphans implements commands.DiffHost. A workspace outside a
// repository has none.
func (h *diffHost) Orphans(ctx context.Context) []commands.DiffTarget {
	found, err := h.trees.Orphans(ctx)
	if err != nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.orphans = make(map[domain.WorktreeID]worktree.Worktree, len(found))
	out := make([]commands.DiffTarget, 0, len(found))
	for _, wt := range found {
		h.orphans[wt.ID] = wt
		dt := target(wt)
		dt.Orphan = true
		out = append(out, dt)
	}
	return out
}

// Reap implements commands.DiffHost.
func (h *diffHost) Reap(ctx context.Context, id domain.WorktreeID) error {
	h.mu.Lock()
	wt, ok := h.orphans[id]
	h.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", worktree.ErrUnknown, id)
	}
	return h.trees.Reap(ctx, wt)
}

// Refresh implements commands.DiffHost.
func (h *diffHost) Refresh(ctx context.Context, id domain.WorktreeID) error {
	return h.trees.diffs.Refresh(ctx, id)
}

// Diff implements commands.DiffHost.
func (h *diffHost) Diff(ctx context.Context, id domain.WorktreeID, path string) (domain.FileDiff, error) {
	return h.trees.diffs.Diff(ctx, id, path)
}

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
