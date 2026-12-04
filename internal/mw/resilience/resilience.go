// Package resilience keeps model calls alive over an unreliable
// upstream. It wraps a [ports.Provider], retries failed calls with
// exponential backoff and full jitter, and resumes a broken answer from
// the text already received, so one upstream error never ends a session.
// Every delta is forwarded the moment it arrives; only text replayed
// after a resume is held back until its overlap with the broken answer
// is known.
package resilience

import (
	"context"
	"fmt"
	"iter"
	"math/rand/v2"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// retryableError is a failure detected here rather than reported by the
// upstream. Sending the call again may succeed.
type retryableError string

func (e retryableError) Error() string { return string(e) }

// Retryable implements [ports.Retryable].
func (retryableError) Retryable() bool { return true }

// Failures the wrapper detects itself.
const (
	// ErrStalled: the upstream sent nothing for longer than the first
	// byte or stall timeout.
	ErrStalled retryableError = "resilience: upstream stalled"
	// ErrTruncated: the stream ended without a done chunk.
	ErrTruncated retryableError = "resilience: stream ended before it completed"
)

// GaveUpError is returned once the retry budget is spent. Err is the
// last failure; Elapsed how long the call kept trying.
type GaveUpError struct {
	Attempts int
	Elapsed  time.Duration
	Err      error
}

func (e *GaveUpError) Error() string {
	return fmt.Sprintf("resilience: gave up after %d attempts over %s: %v", e.Attempts, e.Elapsed.Round(time.Second), e.Err)
}

func (e *GaveUpError) Unwrap() error { return e.Err }

// Deps are the wrapper's view of time and chance; tests replace them.
type Deps struct {
	Clock ports.Clock
	// Sleep waits d, or returns ctx's error if ctx ends first.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a uniformly random duration in [0, ceiling].
	Jitter func(ceiling time.Duration) time.Duration
	// Gate, if set, admits each try: it waits for a slot and returns its
	// release, which hears how the try ended (nil when it succeeded) so
	// the gate can adapt its limit. The wait comes before the first-byte
	// watchdog starts, so queueing behind other agents never counts as a
	// stalled upstream, and no slot is held while backing off between
	// tries.
	Gate func(ctx context.Context) (release func(outcome error), err error)
}

// admit waits for the gate, if there is one.
func (d Deps) admit(ctx context.Context) (release func(outcome error), err error) {
	if d.Gate == nil {
		return func(error) {}, nil
	}
	return d.Gate(ctx)
}

// SystemDeps uses the wall clock, real timers and math/rand.
func SystemDeps() Deps {
	return Deps{Clock: ports.SystemClock{}, Sleep: sleep, Jitter: jitter}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-t.C:
		return nil
	}
}

func jitter(ceiling time.Duration) time.Duration {
	if ceiling <= 0 {
		return 0
	}
	return rand.N(ceiling + 1) //nolint:gosec // backoff jitter needs no cryptographic randomness
}

// Provider is a [ports.Provider] that survives upstream failures.
type Provider struct {
	inner  ports.Provider
	cfg    config.Retry
	deps   Deps
	policy policy
}

var _ ports.Provider = (*Provider)(nil)

// Wrap returns inner with retries and resumption.
func Wrap(inner ports.Provider, cfg config.Retry, deps Deps) *Provider {
	return &Provider{inner: inner, cfg: cfg, deps: deps, policy: policy{cfg: cfg, deps: deps}}
}

// Models lists the catalogue, retrying like any other call.
func (p *Provider) Models(ctx context.Context) ([]domain.Model, error) {
	start := p.deps.Clock.Now()
	for attempt := 1; ; attempt++ {
		models, err := p.listModels(ctx)
		if err == nil {
			return models, nil
		}
		d, err := p.policy.next(ctx, attempt, start, err)
		if err != nil {
			return nil, err
		}
		if err := p.deps.Sleep(ctx, d); err != nil {
			return nil, err
		}
	}
}

// listModels runs one Models try through the gate.
func (p *Provider) listModels(ctx context.Context) (models []domain.Model, err error) {
	release, err := p.deps.admit(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { release(err) }()
	return p.inner.Models(ctx)
}

// Stream runs req, retrying and resuming until the answer completes,
// the failure is not retryable, or the budget is spent. Between tries it
// yields a [domain.Reconnecting] chunk, and before the first content of
// a resumed try a [domain.Resumed] chunk.
func (p *Provider) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		t := newTurn(p.cfg, yield)
		start := p.deps.Clock.Now()
		cur := req
		for attempt := 1; ; attempt++ {
			done, failure := p.try(ctx, cur, t)
			if done {
				return
			}
			if t.calls > 0 && ctx.Err() == nil {
				// Tool calls arrive whole, and a resumed call would have to
				// repeat them. The turn is usable as it stands: end it.
				if t.flush() {
					yield(domain.DoneChunk{Reason: domain.StopToolUse}, nil)
				}
				return
			}
			d, err := p.policy.next(ctx, attempt, start, failure)
			if err != nil {
				if t.flush() {
					yield(nil, err)
				}
				return
			}
			notice := domain.Reconnecting{
				Attempt: attempt + 1, Max: p.cfg.Attempts, Delay: d, Reason: failure.Error(),
				Upstream: ports.IsOverloaded(failure),
			}
			if !t.flush() || !yield(notice, nil) {
				return
			}
			if err := p.deps.Sleep(ctx, d); err != nil {
				yield(nil, err)
				return
			}
			cur = t.resume(req, attempt+1)
		}
	}
}

// try runs one attempt. done means the stream completed or the consumer
// stopped; otherwise err says why the attempt failed.
func (p *Provider) try(ctx context.Context, req domain.Request, t *turn) (done bool, err error) {
	release, err := p.deps.admit(ctx)
	if err != nil {
		return false, err
	}
	defer func() { release(err) }()
	actx, cancel := context.WithCancel(ctx)
	defer cancel()
	wd := newWatchdog(cancel, p.cfg.FirstByteTimeout.Std())
	defer wd.stop()
	for c, err := range p.inner.Stream(actx, req) {
		wd.stop()
		if err != nil {
			return false, wd.explain(ctx, err)
		}
		if !t.admit(c) {
			return true, nil
		}
		if _, end := c.(domain.DoneChunk); end {
			return true, nil
		}
		wd.arm(p.cfg.StallTimeout.Std())
	}
	return false, wd.explain(ctx, ErrTruncated)
}
