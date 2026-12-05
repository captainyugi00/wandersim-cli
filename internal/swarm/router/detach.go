package router

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// A detached run's lifecycle: the spawn tool returns once the run has
// started (started); the run goes on under the run manager while the
// caller's turns come and go; when it ends its report is held (ended)
// and Reports is signalled, so the shell gives an idle main agent a
// turn (Wake). The first turn after the end, woken or the user's,
// settles the report (settle): the run's branch is offered to the user,
// its outcome shown, and its report posted to the caller's mailbox,
// which the turn then delivers to the model. wait_run takes a run's
// report straight into the waiting turn instead.

// ErrNoRun is a wait on a run the caller has not started, or whose
// report already reached it.
var ErrNoRun = errors.New("no run of yours is going with that id; its report may have reached you already")

// hold lets run go on beside its caller's turns, its report held for the
// caller's next turn. It reports false when the run has already ended:
// the caller then reports it at once.
func (r *Router) hold(j *job, run *runs.Run) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !j.detach(run, true) {
		return false
	}
	r.detached = append(r.detached, j)
	return true
}

// ended records how j's run ended. A held report waits for the caller's
// next turn, and Reports says so; a run sent to the background by its
// caller's turn reports to its mailbox at once.
func (r *Router) ended(ctx context.Context, j *job, run domain.RunID, summary string, res executor.Result, err error) {
	status := outcome(ctx, err)
	detached, held := j.finish(status, summary, res, err)
	switch {
	case held:
		r.signal()
	case detached:
		r.deliver(j.caller, run, r.label(run), status, summary, res, "")
	}
}

// outcome is how a run that returned err ended, as the run manager
// records it.
func outcome(ctx context.Context, err error) domain.RunStatus {
	switch {
	case err == nil:
		return domain.RunDone
	case errors.Is(err, domain.ErrPartial):
		return domain.RunPartial
	case ctx.Err() != nil:
		return domain.RunCancelled
	}
	return domain.RunFailed
}

// signal wakes Reports' reader, once however many runs end.
func (r *Router) signal() {
	select {
	case r.reports() <- struct{}{}:
	default:
	}
}

func (r *Router) reports() chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ready == nil {
		r.ready = make(chan struct{}, 1)
	}
	return r.ready
}

// Reports is signalled when a detached run ends, so its report waits.
// One signal may stand for several reports; Pending says whether any
// still waits.
func (r *Router) Reports() <-chan struct{} { return r.reports() }

// Pending reports whether a detached run's report waits for a turn.
func (r *Router) Pending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.detached, (*job).ended)
}

// Wake runs the main agent's turn on the reports that wait: each is
// settled and posted, then the agent answers. With none waiting it does
// nothing.
func (r *Router) Wake(ctx context.Context) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if r.Ready != nil {
			if err := r.Ready(ctx); err != nil {
				yield(nil, err)
				return
			}
		}
		if !r.settle(ctx, yield) {
			return
		}
		for c, err := range r.Single.Wake(ctx) {
			if !yield(c, err) {
				return
			}
		}
	}
}

// takeEnded removes and returns the detached runs that have ended,
// oldest first.
func (r *Router) takeEnded() []*job {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*job
	r.detached = slices.DeleteFunc(r.detached, func(j *job) bool {
		if j.ended() {
			out = append(out, j)
			return true
		}
		return false
	})
	return out
}

// claim removes j from the detached runs; it reports false when a turn
// already took it.
func (r *Router) claim(j *job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.detached)
	r.detached = slices.DeleteFunc(r.detached, func(x *job) bool { return x == j })
	return len(r.detached) < n
}

// settle hands the running turn the reports of the runs that ended:
// each run's outcome is shown, its branch settled by swarm.apply (the
// offer card shows in this turn), and its report posted to the caller's
// mailbox for the turn to deliver. It reports false once the turn's
// consumer stopped.
func (r *Router) settle(ctx context.Context, yield func(domain.Chunk, error) bool) bool {
	for _, j := range r.takeEnded() {
		label := j.run.Label
		if !yield(domain.RunReported{Run: j.run.ID, Label: label, Status: j.status, Summary: j.summary}, nil) {
			return false
		}
		next := r.next(ctx, j.run.ID, label, j.res, j.err)
		r.deliver(j.caller, j.run.ID, label, j.status, j.summary, j.res, next)
	}
	return true
}

// started is the first report of a detached run: its id, label, status
// and plan, and where its report will arrive.
func (r *Router) started(run *runs.Run, p plan.Plan) string {
	out := report{Run: run.ID, Label: run.Label, Status: run.Status().String(), Note: r.Text.Background}
	for _, l := range p.Layers {
		pl := planLayer{Layer: l.ID, Steps: make([]planStep, 0, len(l.Steps))}
		for _, s := range l.Steps {
			pl.Steps = append(pl.Steps, planStep{Step: s.ID, Category: s.Category.String()})
		}
		out.Plan = append(out.Plan, pl)
	}
	return encode(out)
}

// Wait implements tools.Spawner: it follows one of the caller's
// detached runs in its turn until the run ends, and returns its report;
// the run's branch is settled in this turn. It returns sooner, the run
// still going, when the timeout passes, the user speaks (Interject) or
// the turn is sent to the background.
func (r *Router) Wait(ctx context.Context, req tools.WaitRequest) (string, error) {
	j, err := r.waitable(req.Caller, req.Run)
	if err != nil {
		return "", err
	}
	// Waiting on purpose: a nested caller's lease must not lapse.
	defer liveness.Hold(ctx)()
	spoke, stop := r.listen()
	defer stop()
	timer := time.NewTimer(r.waitFor(req.Timeout))
	defer timer.Stop()
	show, label := chat.Show(ctx), j.run.Label
	show(j.tracker.snapshot(req.Call, label))
	for {
		select {
		case <-j.tracker.changed:
			show(j.tracker.snapshot(req.Call, label))
		case <-j.run.Done():
			show(j.tracker.snapshot(req.Call, label))
			if !r.claim(j) {
				return "", fmt.Errorf("%w: %s", ErrNoRun, j.run.ID)
			}
			next := r.next(ctx, j.run.ID, label, j.res, j.err)
			return r.report(j.run.ID, label, j.status, j.summary, j.res, r.AnswerRunes, next), j.err
		case <-timer.C:
			return r.going(j, r.Text.Waited), nil
		case <-spoke:
			return r.going(j, r.Text.UserSpoke), nil
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), domain.ErrBackground) {
				return r.going(j, r.Text.Background), nil
			}
			return "", context.Cause(ctx)
		}
	}
}

// waitFor is how long a wait lasts: what the model asked, within
// swarm.wait_timeout, which is also the default.
func (r *Router) waitFor(asked time.Duration) time.Duration {
	limit := r.WaitTimeout
	switch {
	case limit <= 0 && asked <= 0:
		return time.Duration(math.MaxInt64)
	case limit <= 0:
		return asked
	case asked <= 0:
		return limit
	}
	return min(asked, limit)
}

// going is a still-running run's report, with a note on why the wait
// ended.
func (r *Router) going(j *job, note string) string {
	return encode(report{Run: j.run.ID, Label: j.run.Label, Status: j.run.Status().String(), Note: note})
}

// waitable is the caller's detached run id, or, for an empty id, its
// newest one.
func (r *Router) waitable(caller domain.AgentID, id domain.RunID) (*job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.detached) - 1; i >= 0; i-- {
		j := r.detached[i]
		if j.caller == caller && (id == "" || j.run.ID == id || strings.EqualFold(j.run.Label, string(id))) {
			return j, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrNoRun, id)
}

// listen returns a channel closed when the user next speaks, and stops
// listening.
func (r *Router) listen() (<-chan struct{}, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.spoke == nil {
		r.spoke = make(chan struct{})
	}
	r.waiters++
	return r.spoke, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.waiters--
	}
}

// Interject tells waiting callers that the user sent a message: their
// waits end, the runs still going. It reports whether any was waiting,
// so the shell knows the message ends the wait.
func (r *Router) Interject() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.waiters == 0 {
		return false
	}
	close(r.spoke)
	r.spoke = make(chan struct{})
	return true
}

// planLayer and planStep are a started run's plan in its first report.
type planLayer struct {
	Layer domain.LayerID `json:"layer"`
	Steps []planStep     `json:"steps"`
}

type planStep struct {
	Step     domain.StepID `json:"step"`
	Category string        `json:"category"`
}
