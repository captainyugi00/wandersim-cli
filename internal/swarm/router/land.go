package router

import (
	"context"
	"fmt"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
)

// Landing is a finished run's work, on its branch.
type Landing struct {
	Run    domain.RunID
	Label  string
	Branch string
	// Passed says the run finished and every step passed its checks.
	Passed bool
}

// Lander takes runs' branches into the workspace (mw/worktree, wired in
// internal/app). Only the user applies a branch: through the offer
// card, swarm.apply auto, or /merge, never the model.
type Lander interface {
	// Land remembers a run's branch, so /merge can apply it later.
	Land(l Landing)
	// Clean reports that the workspace has no uncommitted changes.
	Clean(ctx context.Context) bool
	// Apply merges l's branch into the workspace's current branch.
	Apply(ctx context.Context, l Landing) consent.Applied
}

// landing is the run's work, when there is a branch to apply: agents
// changed files on it.
func landing(run domain.RunID, label string, res executor.Result, err error) (Landing, bool) {
	if !res.Work.Changed || res.Work.Branch == "" {
		return Landing{}, false
	}
	passed := err == nil
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			passed = passed && s.Err == nil && s.Report.Passed()
		}
	}
	return Landing{Run: run, Label: label, Branch: res.Work.Branch, Passed: passed}, true
}

// land records a finished run's branch.
func (r *Router) land(run domain.RunID, label string, res executor.Result, err error) {
	if l, ok := landing(run, label, res, err); ok && r.Land != nil {
		r.Land.Land(l)
	}
}

// next settles a followed run's branch by swarm.apply and says, for the
// model, what became of it. Without a branch to apply it says nothing.
func (r *Router) next(ctx context.Context, run domain.RunID, label string, res executor.Result, err error) string {
	l, ok := landing(run, label, res, err)
	if !ok || r.Land == nil {
		return ""
	}
	switch r.Apply {
	case config.ApplyNever:
		return fmt.Sprintf(r.Text.Kept, l.Label)
	case config.ApplyAuto:
		if l.Passed && r.Land.Clean(ctx) {
			a := r.Land.Apply(ctx, l)
			if r.Offerer != nil {
				// Nothing is asked: the card shows what happened.
				_, _ = r.Offerer.Offer(ctx, consent.Offer{Label: l.Label, Branch: l.Branch, Done: &a})
			}
			return r.applied(l, a)
		}
	case config.ApplyAsk:
	}
	return r.offer(ctx, l)
}

// offer asks the user what to do with l's branch.
func (r *Router) offer(ctx context.Context, l Landing) string {
	if r.Offerer == nil {
		return fmt.Sprintf(r.Text.Kept, l.Label)
	}
	reply, err := r.Offerer.Offer(ctx, consent.Offer{
		Label: l.Label, Branch: l.Branch,
		Apply: func(ctx context.Context) consent.Applied { return r.Land.Apply(ctx, l) },
	})
	if err != nil {
		return fmt.Sprintf(r.Text.Kept, l.Label)
	}
	switch reply.Next {
	case consent.NextApply:
		return r.applied(l, reply.Applied)
	case consent.NextReview:
		return fmt.Sprintf(r.Text.Reviewing, l.Label)
	case consent.NextKeep:
	}
	return fmt.Sprintf(r.Text.Kept, l.Label)
}

func (r *Router) applied(l Landing, a consent.Applied) string {
	if a.OK {
		return fmt.Sprintf(r.Text.Applied, a.Text)
	}
	return fmt.Sprintf(r.Text.NotApplied, a.Text, l.Label)
}
