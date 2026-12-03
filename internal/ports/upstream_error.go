package ports

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// StatusError is an error reply from the model upstream.
type StatusError struct {
	Status int
	// Code is the upstream's machine-readable error code, if any.
	Code string
	Msg  string
	// RetryAfter is the wait the upstream asked for; zero when it named
	// none.
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("upstream %d %s: %s", e.Status, http.StatusText(e.Status), e.Msg)
}

// Retryable reports whether the same call may succeed later: request
// timeouts, rate limits and server errors. Other 4xx replies (bad
// request, auth, credits, unknown model) never change on retry.
func (e *StatusError) Retryable() bool {
	return e.Status == http.StatusRequestTimeout ||
		e.Status == http.StatusTooManyRequests ||
		e.Status >= http.StatusInternalServerError
}

// Delay returns the wait the upstream asked for.
func (e *StatusError) Delay() time.Duration { return e.RetryAfter }

// Retryable is implemented by errors that know whether the failed call
// may succeed if sent again.
type Retryable interface{ Retryable() bool }

// Delayer is implemented by errors that carry a wait requested by the
// upstream.
type Delayer interface{ Delay() time.Duration }

// IsRetryable reports whether any error in err's chain says the call
// may succeed if sent again.
func IsRetryable(err error) bool {
	var r Retryable
	return errors.As(err, &r) && r.Retryable()
}

// RetryDelay returns the wait the upstream asked for, or zero.
func RetryDelay(err error) time.Duration {
	var d Delayer
	if errors.As(err, &d) {
		return d.Delay()
	}
	return 0
}

// ParseRetryAfter reads a Retry-After header: delay-seconds or an HTTP
// date, relative to now. Unparseable or past values give zero.
func ParseRetryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}
