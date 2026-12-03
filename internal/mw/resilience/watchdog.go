package resilience

import (
	"context"
	"sync/atomic"
	"time"
)

// watchdog cancels an attempt whose upstream goes quiet. It runs only
// while the wrapper waits on the upstream: time the consumer spends on a
// chunk never counts as a stall.
type watchdog struct {
	timer *time.Timer
	fired atomic.Bool
}

func newWatchdog(cancel context.CancelFunc, d time.Duration) *watchdog {
	w := &watchdog{}
	w.timer = time.AfterFunc(d, func() {
		w.fired.Store(true)
		cancel()
	})
	return w
}

func (w *watchdog) stop()               { w.timer.Stop() }
func (w *watchdog) arm(d time.Duration) { w.timer.Reset(d) }

// explain turns the error an attempt ended with into the failure to
// report: a stall when the watchdog cut it off, unless the caller itself
// cancelled.
func (w *watchdog) explain(parent context.Context, err error) error {
	if w.fired.Load() && parent.Err() == nil {
		return ErrStalled
	}
	return err
}
