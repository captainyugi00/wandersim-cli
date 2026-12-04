package resilience

import (
	"context"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// policy decides whether and when to try again. Its budget is time
// (retry.max_elapsed), so a call rides out an upstream outage of that
// length however many tries it takes; retry.attempts, when set, caps
// the tries too.
type policy struct {
	cfg  config.Retry
	deps Deps
}

// next returns the wait before attempt+1, or the error to give the
// caller: ctx's cause, a non-retryable failure as is, or a
// [GaveUpError] once the budget is spent. The wait is exponential
// backoff with full jitter, at least what the upstream asked for in
// Retry-After, and never past the budget: the last try lands on it.
func (p policy) next(ctx context.Context, attempt int, start time.Time, failure error) (time.Duration, error) {
	if ctx.Err() != nil {
		return 0, context.Cause(ctx)
	}
	if !ports.IsRetryable(failure) {
		return 0, failure
	}
	elapsed := p.deps.Clock.Now().Sub(start)
	rest := p.cfg.MaxElapsed.Std() - elapsed
	asked := ports.RetryDelay(failure)
	if (p.cfg.Attempts > 0 && attempt >= p.cfg.Attempts) || rest <= 0 || asked > rest {
		return 0, &GaveUpError{Attempts: attempt, Elapsed: elapsed, Err: failure}
	}
	return min(max(p.deps.Jitter(p.ceiling(attempt)), asked), rest), nil
}

// ceiling is the backoff cap after attempt: BaseDelay doubled per
// attempt, never above MaxDelay.
func (p policy) ceiling(attempt int) time.Duration {
	base, limit := p.cfg.BaseDelay.Std(), p.cfg.MaxDelay.Std()
	d := base
	for range attempt - 1 {
		if d >= limit/2 {
			return limit
		}
		d *= 2
	}
	return min(d, limit)
}
