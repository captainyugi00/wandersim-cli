// Package upstream decides how model calls reach the model API: which
// provider answers each call ([Switch]) and how many API requests may
// be in flight at once across the whole process ([Gate]).
package upstream

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Gate bounds the API requests in flight at once. One Gate serves every
// agent and session in the process, so the account-wide limit holds
// however many agents run.
//
// Its limit adapts (additive increase, multiplicative decrease): a try
// that ends overloaded (429, 502, 503) shrinks it, at most once per
// ShrinkEvery and never below Min, so a burst of agents stops hammering
// a struggling upstream; GrowAfter successes in a row grow it by one, up
// to Max. Requests already in flight are never cut: a shrunk limit only
// holds back new ones until enough of them end.
//
// Waiters queue first come, first served. The gate starts no
// goroutines, and a waiter whose context ends leaves at once.
type Gate struct {
	o GateOptions

	mu       sync.Mutex
	limit    int
	inFlight int
	peak     int
	// streak counts successes since the limit last moved or a try was
	// overloaded.
	streak int
	// shrunk is when the limit last shrank.
	shrunk time.Time
	// waiters are closed, oldest first, as slots free up.
	waiters []chan struct{}
}

// GateOptions tune a gate (config api.max_concurrent, api.adaptive).
type GateOptions struct {
	// Max is the limit the gate starts at and grows back to.
	Max int
	// Min is the lowest the limit shrinks to.
	Min int
	// GrowAfter successes in a row grow the limit by one.
	GrowAfter int
	// Shrink multiplies the limit on an overloaded try.
	Shrink float64
	// ShrinkEvery spaces shrinks, so one burst of failures that were all
	// in flight together shrinks the limit once.
	ShrinkEvery time.Duration
	Clock       ports.Clock
}

// GateOptionsFrom reads a gate's options from the API configuration.
func GateOptionsFrom(cfg config.API, clock ports.Clock) GateOptions {
	a := cfg.Adaptive
	return GateOptions{
		Max: cfg.MaxConcurrent, Min: a.Min, GrowAfter: a.GrowAfter, Shrink: a.Shrink,
		ShrinkEvery: a.ShrinkEvery.Std(), Clock: clock,
	}
}

// NewGate returns a gate that lets n requests through at once and never
// adapts.
func NewGate(n int) *Gate { return NewAdaptive(GateOptions{Max: n, Min: n}) }

// NewAdaptive returns a gate whose limit starts at o.Max and adapts
// between o.Min and o.Max.
func NewAdaptive(o GateOptions) *Gate {
	o.Max = max(o.Max, 1)
	o.Min = min(max(o.Min, 1), o.Max)
	o.GrowAfter = max(o.GrowAfter, 1)
	if o.Clock == nil {
		o.Clock = ports.SystemClock{}
	}
	return &Gate{o: o, limit: o.Max}
}

// Acquire waits for a slot and returns its release, which is idempotent
// and takes how the request ended: nil for a success, an error the
// gate reads with [ports.IsOverloaded]. Waiting is on purpose: the
// agent's liveness clock is held meanwhile, so a queue of agents is
// never reaped as hung.
func (g *Gate) Acquire(ctx context.Context) (release func(outcome error), err error) {
	g.mu.Lock()
	if len(g.waiters) == 0 && g.inFlight < g.limit {
		g.admit()
		g.mu.Unlock()
		return g.releaser(), nil
	}
	turn := make(chan struct{})
	g.waiters = append(g.waiters, turn)
	g.mu.Unlock()

	held := liveness.Hold(ctx)
	defer held()
	select {
	case <-turn:
		return g.releaser(), nil
	case <-ctx.Done():
	}
	g.mu.Lock()
	i := slices.Index(g.waiters, turn)
	if i >= 0 {
		g.waiters = slices.Delete(g.waiters, i, i+1)
	}
	g.mu.Unlock()
	if i < 0 {
		// The slot was granted as ctx ended: hand it on, unused.
		g.release(nil, false)
	}
	return nil, context.Cause(ctx)
}

// admit takes a slot; g.mu is held.
func (g *Gate) admit() {
	g.inFlight++
	g.peak = max(g.peak, g.inFlight)
}

// releaser returns an idempotent release of one slot.
func (g *Gate) releaser() func(error) {
	var once sync.Once
	return func(outcome error) { once.Do(func() { g.release(outcome, true) }) }
}

// release frees a slot, adapts the limit to outcome when observe is
// set, and admits the waiters that now fit.
func (g *Gate) release(outcome error, observe bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inFlight--
	if observe {
		g.observe(outcome)
	}
	for len(g.waiters) > 0 && g.inFlight < g.limit {
		next := g.waiters[0]
		g.waiters = g.waiters[1:]
		g.admit()
		close(next)
	}
}

// observe moves the limit after a request ended; g.mu is held. Other
// failures (a cancelled call, a refused key) say nothing about load.
func (g *Gate) observe(outcome error) {
	switch {
	case outcome == nil:
		g.streak++
		if g.streak >= g.o.GrowAfter && g.limit < g.o.Max {
			g.limit++
			g.streak = 0
		}
	case ports.IsOverloaded(outcome):
		g.streak = 0
		now := g.o.Clock.Now()
		if !g.shrunk.IsZero() && now.Sub(g.shrunk) < g.o.ShrinkEvery {
			return
		}
		g.shrunk = now
		g.limit = max(g.o.Min, int(float64(g.limit)*g.o.Shrink))
	}
}

// GateState is a gate at one moment.
type GateState struct {
	// Limit is the current limit; Max the one it grows back to.
	Limit, Max int
	// InFlight hold a slot; Waiting queue for one.
	InFlight, Waiting int
}

// State is the gate now, for /status.
func (g *Gate) State() GateState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GateState{Limit: g.limit, Max: g.o.Max, InFlight: g.inFlight, Waiting: len(g.waiters)}
}

// InFlight is how many requests hold a slot now.
func (g *Gate) InFlight() int { return g.State().InFlight }

// Peak is the most requests that held a slot at once.
func (g *Gate) Peak() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.peak
}

// Limit is the gate's current limit.
func (g *Gate) Limit() int { return g.State().Limit }
