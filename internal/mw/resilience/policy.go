package resilience

import (
	"context"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// policy decides whether and when to try again.
type policy struct {
	cfg  config.Retry
	deps Deps
}

// next returns the wait before attempt+1, or the error to give the
// caller: ctx's error, a non-retryable failure as is, or a
// [GaveUpError] once attempts or elapsed time run out.
func (p policy) next(ctx context.Context, attempt int, start time.Time, failure error) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !ports.IsRetryable(failure) {
		return 0, failure
	}
	if attempt >= p.cfg.Attempts {
		return 0, &GaveUpError{Attempts: attempt, Err: failure}
	}
	d := max(p.deps.Jitter(p.ceiling(attempt)), ports.RetryDelay(failure))
	if p.deps.Clock.Now().Sub(start)+d > p.cfg.MaxElapsed.Std() {
		return 0, &GaveUpError{Attempts: attempt, Err: failure}
	}
	return d, nil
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
