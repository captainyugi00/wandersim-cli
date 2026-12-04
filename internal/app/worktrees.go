package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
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

// runSpaces gives swarm runs their worktrees: one per run, collecting
// the work its agents merge back, and one per writing agent, branched
// from the run's latest merged work.
type runSpaces struct{ m *worktree.Manager }

var _ executor.Workspaces = runSpaces{}

// Open implements executor.Workspaces. Outside a repository (or without
// git) the run shares the workspace.
func (r runSpaces) Open(ctx context.Context, run string) (executor.RunSpace, error) {
	if _, err := r.m.Repo(ctx); err != nil {
		if errors.Is(err, worktree.ErrNotRepo) {
			return nil, nil //nolint:nilnil // no repository: the run shares the workspace
		}
		return nil, err
	}
	wt, err := r.m.CreateQueued(ctx, domain.AgentID(run), "")
	if err != nil {
		return nil, err
	}
	return runTree{m: r.m, wt: wt}, nil
}

// runTree is a run's worktree.
type runTree struct {
	m  *worktree.Manager
	wt worktree.Worktree
}

func (r runTree) Dir() string { return r.wt.Path }

// Checkout implements executor.RunSpace: at worktree.max_active it
// queues for a free worktree.
func (r runTree) Checkout(ctx context.Context, agent domain.AgentID) (executor.Checkout, error) {
	wt, err := r.m.CreateQueued(ctx, agent, r.wt.Branch)
	if err != nil {
		return nil, err
	}
	return agentTree{run: r, wt: wt}, nil
}

// Close implements executor.RunSpace: the if_clean policy keeps the
// run's worktree when agents merged work into it, for review in /diff,
// and the run's summary names its branch.
func (r runTree) Close(ctx context.Context) (executor.Work, error) {
	work := executor.Work{Branch: r.wt.Branch}
	clean, cerr := r.m.Clean(ctx, r.wt)
	work.Changed = cerr == nil && !clean
	return work, errors.Join(cerr, r.m.Finish(ctx, r.wt.ID))
}

// agentTree is a writing agent's worktree.
type agentTree struct {
	run runTree
	wt  worktree.Worktree
}

func (a agentTree) Dir() string { return a.wt.Path }

// Merge implements executor.Checkout: commit the agent's changes, if
// any, and merge them into the run's worktree.
func (a agentTree) Merge(ctx context.Context, commit, merge string) error {
	committed, err := a.run.m.Commit(ctx, a.wt.ID, commit)
	if err != nil || !committed {
		return err
	}
	return a.run.m.Merge(ctx, a.run.wt.ID, a.wt.ID, merge)
}

// Finish implements executor.Checkout.
func (a agentTree) Finish(ctx context.Context) error { return a.run.m.Finish(ctx, a.wt.ID) }
