package router

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// lander fakes the workspace: it records landings and applies.
type lander struct {
	dirty bool
	fail  bool

	mu      sync.Mutex
	landed  []Landing
	applied []Landing
}

func (l *lander) Land(x Landing) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.landed = append(l.landed, x)
}

func (l *lander) Clean(context.Context) bool { return !l.dirty }

func (l *lander) Apply(_ context.Context, x Landing) consent.Applied {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail {
		return consent.Applied{Text: "conflicts in calc.go."}
	}
	l.applied = append(l.applied, x)
	return consent.Applied{Text: "merged " + x.Label, OK: true}
}

// offerer answers the offer card with next, applying when asked to.
type offerer struct {
	next   consent.Next
	offers []consent.Offer
}

func (o *offerer) Offer(ctx context.Context, x consent.Offer) (consent.Reply, error) {
	o.offers = append(o.offers, x)
	if x.Done != nil {
		return consent.Reply{Next: consent.NextApply, Applied: *x.Done}, nil
	}
	r := consent.Reply{Next: o.next}
	if o.next == consent.NextApply {
		r.Applied = x.Apply(ctx)
	}
	return r, nil
}

// branchRun is a run whose agents changed files on its branch; with
// failing, its last step fails its checks and the run fails.
func branchRun(changed, failing bool) RunFunc {
	return func(_ context.Context, p plan.Plan, id domain.RunID, _ Publisher) (executor.Result, error) {
		res := executor.Result{Work: executor.Work{Branch: "wandersim/s/" + string(id), Changed: changed}}
		var err error
		for _, l := range p.Layers {
			lr := executor.LayerResult{Layer: l.ID}
			for _, s := range l.Steps {
				sr := executor.StepResult{Step: s, Agent: domain.AgentID(string(id) + "/" + string(s.ID)), Attempts: 1}
				sr.Report = verify.Report{Verdicts: []verify.Verdict{{Verifier: "test", Passed: true}}}
				lr.Steps = append(lr.Steps, sr)
			}
			res.Layers = append(res.Layers, lr)
		}
		if failing {
			last := &res.Layers[len(res.Layers)-1].Steps[0]
			last.Report = verify.Report{Verdicts: []verify.Verdict{{Verifier: "test", Detail: "FAIL"}}}
			last.Err = executor.ErrVerification
			err = fmt.Errorf("%w: %w", executor.ErrLayerFailed, executor.ErrVerification)
		}
		return res, err
	}
}

func TestFollowedRunsAreSettledBySwarmApply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    config.ApplyMode
		next    consent.Next
		failing bool
		dirty   bool
		fail    bool
		// asked: the card asked; shown: it only showed an apply.
		asked, shown, applied bool
		want                  string
	}{
		{name: "ask, apply now", mode: config.ApplyAsk, next: consent.NextApply, asked: true, applied: true, want: "applied the run's work"},
		{name: "ask, review", mode: config.ApplyAsk, next: consent.NextReview, asked: true, want: "reviewing the run's branch in /diff"},
		{name: "ask, keep", mode: config.ApplyAsk, next: consent.NextKeep, asked: true, want: "kept the run's branch"},
		{name: "ask, apply fails", mode: config.ApplyAsk, next: consent.NextApply, fail: true, asked: true, want: "was not applied: conflicts in calc.go."},
		{name: "auto, every check passed", mode: config.ApplyAuto, shown: true, applied: true, want: "applied the run's work"},
		{name: "auto, a check failed: ask", mode: config.ApplyAuto, failing: true, next: consent.NextKeep, asked: true, want: "kept the run's branch"},
		{name: "auto, dirty tree: ask", mode: config.ApplyAuto, dirty: true, next: consent.NextApply, asked: true, applied: true, want: "applied"},
		{name: "never", mode: config.ApplyNever, want: "kept the run's branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newRouter(t, nil, branchRun(true, tc.failing))
			r.AskFirst = false
			land, card := &lander{dirty: tc.dirty, fail: tc.fail}, &offerer{next: tc.next}
			r.Land, r.Offerer, r.Apply = land, card, tc.mode
			_, text, _ := collect(t, turn(context.Background(), r, swarmReq()))
			rep := decode(t, text)
			if !strings.Contains(rep.Next, tc.want) || !strings.Contains(rep.Summary, "do not merge it yourself") {
				t.Fatalf("next %q, summary %q: want %q", rep.Next, rep.Summary, tc.want)
			}
			if len(land.landed) != 1 || land.landed[0].Branch != rep.Branch || land.landed[0].Label != rep.Label ||
				land.landed[0].Passed == tc.failing {
				t.Fatalf("landed %+v", land.landed)
			}
			asked := len(card.offers) == 1 && card.offers[0].Done == nil && card.offers[0].Apply != nil
			shown := len(card.offers) == 1 && card.offers[0].Done != nil
			if asked != tc.asked || shown != tc.shown || (len(land.applied) == 1) != tc.applied {
				t.Fatalf("offers %+v, applied %+v", card.offers, land.applied)
			}
			if asked && card.offers[0].Label != rep.Label {
				t.Fatalf("the card names the run: %+v", card.offers[0])
			}
		})
	}
}

// TestNothingToSettle: a run that changed nothing offers nothing, and a
// detached run is remembered for /merge when it ends and offered in
// the turn that takes its report.
func TestNothingToSettle(t *testing.T) {
	r, _ := newRouter(t, nil, branchRun(false, false))
	r.AskFirst = false
	land, card := &lander{}, &offerer{}
	r.Land, r.Offerer = land, card
	_, text, err := collect(t, turn(context.Background(), r, swarmReq()))
	if err != nil {
		t.Fatal(err)
	}
	if rep := decode(t, text); rep.Next != "" || len(card.offers) != 0 || len(land.landed) != 0 {
		t.Fatalf("unchanged run: next %q offers %d landed %d", rep.Next, len(card.offers), len(land.landed))
	}

	// The run waits until the tool has returned, so it is detached
	// before it ends.
	gate, changed := make(chan struct{}), branchRun(true, false)
	gated := func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
		<-gate
		return changed(ctx, p, id, pub)
	}
	r, _ = newRouter(t, nil, gated)
	r.AskFirst = false
	r.Land, r.Offerer = land, card
	r.Detach = mainOnly
	if _, _, err := collect(t, turn(context.Background(), r, swarmReq())); err != nil {
		t.Fatal(err)
	}
	live := r.Runs.Live()
	close(gate)
	for _, run := range live {
		<-run.Done()
	}
	land.mu.Lock()
	if len(card.offers) != 0 || len(land.landed) != 1 {
		t.Fatalf("detached run: offers %d landed %d", len(card.offers), len(land.landed))
	}
	land.mu.Unlock()
	// The turn that takes its report offers its branch.
	if _, _, err := collect(t, r.Wake(context.Background())); err != nil {
		t.Fatal(err)
	}
	if len(card.offers) != 1 {
		t.Fatalf("the report's turn must offer the branch: offers %d", len(card.offers))
	}
}
