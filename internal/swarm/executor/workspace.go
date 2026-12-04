package executor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// Workspaces isolates a run's agents from the user's checkout and from
// each other (mw/worktree, wired in internal/app).
type Workspaces interface {
	// Open starts run's space: a checkout that collects the run's
	// merged work. It returns nil and no error when the workspace cannot
	// be isolated (it is not a git repository); the run then shares it.
	Open(ctx context.Context, run string) (RunSpace, error)
}

// RunSpace is one run's checkouts.
type RunSpace interface {
	// Dir is the checkout holding the run's merged work so far. Agents
	// that only read work there.
	Dir() string
	// Checkout gives agent a checkout of its own, branched from the
	// merged work. At the active-worktree limit it waits for a free
	// one; it returns when ctx ends.
	Checkout(ctx context.Context, agent domain.AgentID) (Checkout, error)
	// Close ends the run, applies the cleanup policy to its checkout and
	// says where the run's work is.
	Close(ctx context.Context) (Work, error)
}

// Work is where a run's result is, for its summary.
type Work struct {
	// Branch holds the run's merged work; empty when the run shared the
	// workspace.
	Branch string
	// Changed reports that agents merged changes onto Branch. Without
	// them there is nothing to review, and the branch may be gone.
	Changed bool
}

// Checkout is one writing agent's checkout.
type Checkout interface {
	Dir() string
	// Merge commits the agent's work with commit and merges it into the
	// run's checkout with a merge commit carrying merge. A conflict is an
	// error, and the run's checkout is left as it was.
	Merge(ctx context.Context, commit, merge string) error
	// Finish ends the agent's use of the checkout and applies the
	// cleanup policy.
	Finish(ctx context.Context) error
}

// ErrMerge is a step's error when its work could not be merged back.
var ErrMerge = errors.New("merge-back failed")

// space is where one step works.
type space struct {
	// dir is the checkout the agent and its checks work in; empty for
	// the shared workspace.
	dir string
	co  Checkout
	// finish releases co once, however the step ends.
	finish func()
}

// openSpace opens run's space, or returns nil to share the workspace.
func (e *Executor) openSpace(ctx context.Context, run string) (RunSpace, error) {
	if e.o.Workspaces == nil {
		return nil, nil //nolint:nilnil // no space: the run shares the workspace
	}
	rs, err := e.o.Workspaces.Open(ctx, run)
	if err != nil {
		return nil, fmt.Errorf("executor: workspace: %w", err)
	}
	return rs, nil
}

// space places step s: a checkout of its own when its category writes,
// else the run's merged work. Waiting for a checkout does not count as
// silence. finish must be called when the step ends, whatever happened.
func (lr *layerRun) space(at attempt, id domain.AgentID, s plan.Step) (space, error) {
	sp := space{finish: func() {}}
	if lr.rs == nil {
		return sp, nil
	}
	sp.dir = lr.rs.Dir()
	if !slices.Contains(lr.e.o.Writers, s.Category) {
		return sp, nil
	}
	held := at.hold()
	co, err := lr.rs.Checkout(at.ctx, id)
	held()
	if err != nil {
		return sp, err
	}
	// Finish outlives the step's context: a cancelled or reaped step
	// still gets its checkout cleaned up per policy.
	cleanup := context.WithoutCancel(at.ctx)
	sp.dir, sp.co = co.Dir(), co
	sp.finish = sync.OnceFunc(func() { _ = co.Finish(cleanup) })
	return sp, nil
}

// merge brings a passed step's work, checked by report, into the run's
// checkout. On failure the agent says why, as its verdict.
func (e *Executor) merge(at attempt, sp space, id domain.AgentID, s plan.Step, report verify.Report) error {
	if sp.co == nil {
		return nil
	}
	defer at.hold()()
	label := cmp.Or(e.o.Label, string(e.o.Run))
	c := e.o.Text.Commit
	if err := sp.co.Merge(at.ctx, c.Step(s, id, label, report, e.o.SubjectRunes), c.MergeStep(s.ID, label)); err != nil {
		e.publish(domain.AgentSaid{Meta: e.meta(id), Text: fmt.Sprintf(e.o.Text.Conflict, err)})
		return fmt.Errorf("%w: %w", ErrMerge, err)
	}
	return nil
}
