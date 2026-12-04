package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/worktree"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/router"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
)

// newLanding returns the session's landing over trees, worded with
// /merge's copy.
func newLanding(cfg config.Config, trees *agentTrees, mgr *runs.Manager, text executor.CommitText) (*landing, error) {
	cat, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		return nil, err
	}
	spec := commands.Spec{Name: commands.MergeName, Entry: cat[commands.MergeName]}
	return &landing{
		trees: trees, runs: mgr, text: text, del: cfg.Swarm.DeleteMergedBranch,
		report: func(label string, m commands.Merged, err error) (string, bool) {
			return commands.MergeReport(spec, label, m, err, cfg.UI.PickerRows)
		},
	}, nil
}

// landing takes swarm runs' branches into the workspace: it remembers
// every run that changed files (router.Lander) and merges one through
// the worktree manager, for /merge (commands.MergeHost) and the offer
// card. Only the user applies a branch; the model has no tool for it.
type landing struct {
	trees *agentTrees
	runs  *runs.Manager
	text  executor.CommitText
	// del deletes a merged run's branch and worktree
	// (swarm.delete_merged_branch).
	del bool
	// report words an apply for the offer card, as /merge does.
	report func(label string, m commands.Merged, err error) (string, bool)

	mu sync.Mutex
	// done are the finished runs with a branch to apply, oldest first.
	done []router.Landing
}

var (
	_ router.Lander      = (*landing)(nil)
	_ commands.MergeHost = (*landing)(nil)
)

// Land implements router.Lander.
func (l *landing) Land(x router.Landing) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done = append(l.done, x)
}

// Clean implements router.Lander.
func (l *landing) Clean(ctx context.Context) bool {
	dirty, err := l.trees.Dirty(ctx)
	return err == nil && len(dirty) == 0
}

// Apply implements router.Lander: the merge /merge makes, worded the
// same way.
func (l *landing) Apply(ctx context.Context, x router.Landing) consent.Applied {
	m, err := l.merge(ctx, x)
	text, ok := l.report(x.Label, m, err)
	return consent.Applied{Text: text, OK: ok}
}

// MergeRuns implements commands.MergeHost: live runs, then finished
// ones, newest first.
func (l *landing) MergeRuns() []commands.MergeRun {
	var out []commands.MergeRun
	if l.runs != nil {
		live := l.runs.Live()
		for _, r := range slices.Backward(live) {
			out = append(out, commands.MergeRun{Label: r.Label, Running: true})
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range slices.Backward(l.done) {
		out = append(out, commands.MergeRun{Label: x.Label, Branch: x.Branch})
	}
	return out
}

// Merge implements commands.MergeHost: the newest finished run labelled
// label (or on branch label).
func (l *landing) Merge(ctx context.Context, label string) (commands.Merged, error) {
	l.mu.Lock()
	var x router.Landing
	found := false
	for _, d := range slices.Backward(l.done) {
		if d.Label == label || d.Branch == label {
			x, found = d, true
			break
		}
	}
	l.mu.Unlock()
	if !found {
		return commands.Merged{}, fmt.Errorf("%w: %s", errNoRun, label)
	}
	return l.merge(ctx, x)
}

// errNoRun is a /merge of a run this session does not know.
var errNoRun = errors.New("no finished swarm run with changes")

// merge merges x's branch into the workspace's current branch, with a
// merge commit listing the run's commits, and forgets the run. With del
// set, the branch and its worktree go too; failing that is not an
// error: the work is merged, and the branch still shows in /diff.
func (l *landing) merge(ctx context.Context, x router.Landing) (commands.Merged, error) {
	out := commands.Merged{Branch: x.Branch}
	p, err := l.trees.Pending(ctx, x.Branch)
	if err != nil {
		return out, err
	}
	// A merge is not cut short by the turn or shell ending under it:
	// worktree.git_timeout bounds each step.
	ctx = context.WithoutCancel(ctx)
	applied, err := l.trees.Apply(ctx, x.Branch, l.text.ApplyRun(x.Label, p.Commits))
	if errors.Is(err, worktree.ErrNothing) {
		// Merged some other way: nothing is left to offer.
		l.forget(x)
	}
	if err != nil {
		return out, err
	}
	out.Into, out.Head, out.Files = applied.Into, applied.Head, applied.Files
	l.forget(x)
	if l.del {
		out.Deleted = l.trees.Discard(ctx, x.Branch) == nil
	}
	return out, nil
}

// forget drops x from the runs /merge offers.
func (l *landing) forget(x router.Landing) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done = slices.DeleteFunc(l.done, func(d router.Landing) bool { return d.Branch == x.Branch })
}
