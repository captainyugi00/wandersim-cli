// Package upstream decides how model calls reach the model API: which
// provider answers each call ([Switch]) and how many API requests may
// be in flight at once across the whole process ([Gate]).
package upstream

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
)

// Gate bounds the API requests in flight at once. One Gate serves every
// agent and session in the process, so the account-wide limit holds
// however many agents run. It is a buffered channel used as a
// semaphore: it starts no goroutines, and a waiter whose context ends
// leaves at once.
type Gate struct {
	slots chan struct{}
	// peak is the most requests ever in flight at once, for tests and
	// the meter.
	peak atomic.Int64
}

// NewGate returns a gate that lets n requests through at once.
func NewGate(n int) *Gate { return &Gate{slots: make(chan struct{}, max(n, 1))} }

// Acquire waits for a slot and returns its release, which is idempotent.
// Waiting is on purpose: the agent's liveness clock is held meanwhile,
// so a queue of agents is never reaped as hung.
func (g *Gate) Acquire(ctx context.Context) (release func(), err error) {
	select {
	case g.slots <- struct{}{}:
	default:
		held := liveness.Hold(ctx)
		select {
		case g.slots <- struct{}{}:
			held()
		case <-ctx.Done():
			held()
			return nil, ctx.Err()
		}
	}
	g.note()
	var once sync.Once
	return func() { once.Do(func() { <-g.slots }) }, nil
}

// note records the peak in-flight count.
func (g *Gate) note() {
	n := int64(len(g.slots))
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			return
		}
	}
}

// InFlight is how many requests hold a slot now.
func (g *Gate) InFlight() int { return len(g.slots) }

// Peak is the most requests that held a slot at once.
func (g *Gate) Peak() int { return int(g.peak.Load()) }

// Limit is the gate's capacity.
func (g *Gate) Limit() int { return cap(g.slots) }
