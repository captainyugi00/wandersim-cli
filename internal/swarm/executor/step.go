package executor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// ErrHalted is a step's error when its layer stopped before it passed;
// the cause it wraps says why.
var ErrHalted = errors.New("halted")

// Leases tracks step agents' liveness, so a hung agent is reaped.
type Leases interface {
	Register(ctx context.Context, session domain.SessionID, agent domain.AgentID) (context.Context, *liveness.Lease, error)
}

// attempt is one step's agent at work: its context and lease.
type attempt struct {
	ctx   context.Context
	lease *liveness.Lease
}

// hold pauses the liveness clock while the agent waits on purpose (for
// a model slot, or for its checks); release ends the pause.
func (a attempt) hold() (release func()) {
	if a.lease == nil {
		return func() {}
	}
	return a.lease.Hold()
}

// step runs one step to a verdict: spawn its agent, then work and verify
// until the checks pass or the retry budget is spent. A turn that lost
// the upstream (its model calls' retries ran out) is tried again after
// the cool-down, within the same budget. It runs on a pool worker; it
// stops when the layer halts (layer), the pool closes (poolCtx), or the
// liveness tracker reaps the agent.
func (lr *layerRun) step(layer, poolCtx context.Context, id domain.AgentID, s plan.Step) (r StepResult) {
	e := lr.e
	r = StepResult{Step: s, Agent: id}
	ctx, stop := context.WithCancel(layer)
	defer stop()
	defer context.AfterFunc(poolCtx, stop)()
	defer func() {
		if r.Err != nil {
			e.status(id, domain.AgentFailed, e.note(r.Err))
		}
		if e.o.Changes != nil {
			e.o.Changes.Forget(id)
		}
	}()
	var lease *liveness.Lease
	if e.o.Leases != nil {
		var err error
		if ctx, lease, err = e.o.Leases.Register(ctx, e.o.Session, id); err != nil {
			r.Err = err
			return r
		}
		defer lease.Done()
	}
	at := attempt{ctx: ctx, lease: lease}
	fail := func(err error) StepResult {
		r.Err = stopped(layer, at.ctx, err)
		return r
	}

	// The agent joins its layer (the world moves it into the layer's
	// room), then appears idle.
	e.publish(domain.LayerChanged{
		Meta: e.meta(id), Layer: lr.layer, Status: domain.AgentWorking, Done: int(lr.done.Load()), Total: lr.total,
	})
	e.status(id, domain.AgentIdle, s.Brief)
	sp, err := lr.space(at, id, s) //nolint:contextcheck // at carries the step's context
	if err != nil {
		return fail(err)
	}
	// Runs after the agent closes, so nothing writes to its checkout.
	defer sp.finish()
	agent, err := e.o.Spawner.Spawn(ctx, id, s, sp.dir)
	if err != nil {
		return fail(err)
	}
	defer agent.Close()
	if spender, ok := agent.(Spender); ok {
		defer func() { r.Usage, r.Cost = spender.Spent() }()
	}

	prompt := fmt.Sprintf(e.o.Text.Step, lr.task, s.Category, s.Brief)
	for r.Attempts <= e.o.RetryBudget {
		r.Attempts++
		e.status(id, domain.AgentWorking, s.Brief)
		if r.Answer, err = e.turn(at, agent, prompt); err != nil {
			if !lostUpstream(err) || at.ctx.Err() != nil {
				return fail(err)
			}
			r.Err = fmt.Errorf("%w: %w", ErrUpstream, err)
			if r.Attempts > e.o.RetryBudget {
				return r
			}
			e.status(id, domain.AgentIdle, fmt.Sprintf(e.o.Text.Cooling, upstreamCause(err), e.o.Cooldown))
			if err := e.cooldown(at); err != nil {
				return fail(err)
			}
			prompt = e.o.Text.Resume
			continue
		}
		r.Err = nil
		e.status(id, domain.AgentVerifying, s.Brief)
		if r.Report, err = e.verify(at, s, id, sp.dir); err != nil {
			return fail(err)
		}
		if r.Report.Passed() {
			if err := e.merge(at, sp, id, s, r.Report); err != nil {
				r.Err = stopped(layer, at.ctx, err)
				return r
			}
			e.publish(domain.AgentSaid{Meta: e.meta(id), Text: e.o.Text.Verified})
			e.status(id, domain.AgentDone, s.Brief)
			return r
		}
		summary := r.Report.Summary()
		e.publish(domain.AgentSaid{Meta: e.meta(id), Text: summary})
		prompt = fmt.Sprintf(e.o.Text.Retry, summary)
	}
	r.Err = fmt.Errorf("%w: %s", ErrVerification, r.Report.Summary())
	return r
}

// lostUpstream reports whether a turn failed because the upstream was
// unavailable for longer than its model calls' retries ride out: the
// error is one that may pass if the turn is tried again later.
func lostUpstream(err error) bool { return ports.IsRetryable(err) }

// upstreamCause names an upstream failure compactly: the API's status
// and code (after the model, when the error names it), the HTTP status,
// or the transport's failure.
func upstreamCause(err error) string {
	var api *domain.APIError
	var status *ports.StatusError
	var tr *ports.TransportError
	switch {
	case errors.As(err, &api):
		cause := strconv.Itoa(api.Status) + " " + api.Code.String()
		if api.Model != "" {
			cause = string(api.Model) + " " + cause
		}
		return cause
	case errors.As(err, &status):
		return strconv.Itoa(status.Status)
	case errors.As(err, &tr):
		return tr.Kind.String()
	}
	return err.Error()
}

// note is the line a failed step's agent shows: compact for an upstream
// outage, the error itself otherwise.
func (e *Executor) note(err error) string {
	if errors.Is(err, ErrUpstream) {
		return fmt.Sprintf(e.o.Text.Upstream, upstreamCause(err))
	}
	return err.Error()
}

// cooldown waits Cooldown before a step that lost the upstream is tried
// again; the wait does not count as silence.
func (e *Executor) cooldown(at attempt) error {
	if e.o.Cooldown <= 0 {
		return nil
	}
	defer at.hold()()
	t := time.NewTimer(e.o.Cooldown)
	defer t.Stop()
	select {
	case <-at.ctx.Done():
		return context.Cause(at.ctx)
	case <-t.C:
		return nil
	}
}

// turn runs one agent turn while holding a model slot. Waiting for the
// slot does not count as silence.
func (e *Executor) turn(at attempt, a Agent, prompt string) (string, error) {
	held := at.hold()
	release, err := e.o.Slots.Acquire(at.ctx, governor.ClassModel, 1)
	held()
	if err != nil {
		return "", err
	}
	defer release()
	return a.Work(at.ctx, prompt)
}

// verify runs the step's checks; slow commands do not count as silence.
func (e *Executor) verify(at attempt, s plan.Step, id domain.AgentID, dir string) (verify.Report, error) {
	defer at.hold()()
	target := verify.Target{Step: s, Agent: id, Dir: dir}
	if e.o.Changes != nil {
		target.Changed = e.o.Changes.Changed(id)
	}
	return e.o.Verifier.Verify(at.ctx, target)
}

// stopped explains err: ErrHalted when the layer stopped, the cause when
// the step's own context ended (reaped, pool closed), else err itself.
func stopped(layer, step context.Context, err error) error {
	switch {
	case layer.Err() != nil:
		return fmt.Errorf("%w: %w", ErrHalted, context.Cause(layer))
	case step.Err() != nil:
		return context.Cause(step)
	}
	return err
}
