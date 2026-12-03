// Package liveness finds agents that hang and reaps them, so nothing
// stale lingers in the CLI.
//
// An agent is tracked from Register until its lease ends. Every sign of
// life is a heartbeat: an explicit Beat, or any event the agent publishes
// on the bus (Follow feeds them in). An agent silent for StaleAfter is
// marked stale; one silent for ReapAfter more is reaped: its context is
// cancelled with ErrReaped, its release hooks run (worktree, mailbox),
// and it stops being tracked. Each step is published as an
// AgentLivenessChanged event.
//
// Heartbeats are one atomic store. One sweeper goroutine checks every
// tracked agent each Sweep, and it exits when nothing is tracked, so an
// idle CLI pays nothing.
package liveness

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Causes a lease's context is cancelled with; release hooks receive one.
var (
	// ErrDone: the agent ended its lease itself.
	ErrDone = errors.New("liveness: agent finished")
	// ErrReaped: the agent was silent past both timeouts.
	ErrReaped = errors.New("liveness: agent reaped after going silent")
	// ErrClosed: the tracker shut down with the agent still tracked.
	ErrClosed = errors.New("liveness: tracker closed")
)

// ErrTracked is returned when registering an agent that is already
// tracked in the same session.
var ErrTracked = errors.New("liveness: agent already tracked")

// Publisher receives liveness events; the bus satisfies it.
type Publisher interface{ Publish(e domain.Event) int }

// Options configure a Tracker.
type Options struct {
	Sweep      time.Duration
	StaleAfter time.Duration
	ReapAfter  time.Duration
	Clock      ports.Clock
	Events     Publisher
}

// OptionsFrom builds Options from the liveness config section.
func OptionsFrom(cfg config.Liveness, clock ports.Clock, events Publisher) Options {
	return Options{
		Sweep: cfg.Sweep.Std(), StaleAfter: cfg.StaleAfter.Std(), ReapAfter: cfg.ReapAfter.Std(),
		Clock: clock, Events: events,
	}
}

// Key identifies a tracked agent: agent IDs are unique per session.
type Key struct {
	Session domain.SessionID
	Agent   domain.AgentID
}

// Tracker watches every registered agent's heartbeats.
type Tracker struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	leases   map[Key]*Lease
	sweeping bool
	closed   bool
}

// New returns a tracker. Call Close to stop it.
func New(opts Options) *Tracker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Tracker{opts: opts, ctx: ctx, cancel: cancel, leases: make(map[Key]*Lease)}
}

// Register starts tracking an agent. The returned context, derived from
// ctx, is cancelled when the lease ends; the agent must run under it so
// that reaping stops it. The agent counts as live from now.
func (t *Tracker) Register(ctx context.Context, session domain.SessionID, agent domain.AgentID) (context.Context, *Lease, error) {
	key := Key{Session: session, Agent: agent}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, nil, ErrClosed
	}
	if _, ok := t.leases[key]; ok {
		return nil, nil, ErrTracked
	}
	actx, cancel := context.WithCancelCause(ctx)
	l := &Lease{t: t, key: key, cancel: cancel}
	actx = context.WithValue(actx, leaseKey{}, l)
	l.last.Store(t.now())
	t.leases[key] = l
	if !t.sweeping {
		t.sweeping = true
		t.wg.Add(1)
		go t.sweepLoop()
	}
	return actx, l, nil
}

// Observe treats e as a heartbeat from the agent that published it. A
// terminal AgentStatusChanged ends the agent's lease. The tracker's own
// events are ignored.
func (t *Tracker) Observe(e domain.Event) {
	if _, own := e.(domain.AgentLivenessChanged); own {
		return
	}
	m := e.EventMeta()
	t.mu.Lock()
	l := t.leases[Key{Session: m.Session, Agent: m.Agent}]
	t.mu.Unlock()
	if l == nil {
		return
	}
	if s, ok := e.(domain.AgentStatusChanged); ok && s.Status.Terminal() {
		l.Done()
		return
	}
	l.Beat()
}

// Follow observes every event from events until it closes or the
// tracker closes. Subscribe it to the bus so agent activity is a
// heartbeat without agents calling Beat.
func (t *Tracker) Follow(events <-chan domain.Event) {
	t.wg.Go(func() { bus.Drain(events, t.ctx.Done(), t.Observe) })
}

// Status is one tracked agent's liveness.
type Status struct {
	Key
	Liveness domain.Liveness
	// Silent is how long since the agent's last heartbeat.
	Silent time.Duration
	// Held reports a hold in progress (the agent waits on purpose).
	Held bool
}

// Agents lists every tracked agent, ordered by session then agent.
func (t *Tracker) Agents() []Status {
	now := t.now()
	t.mu.Lock()
	out := make([]Status, 0, len(t.leases))
	for _, l := range t.leases {
		out = append(out, Status{
			Key: l.key, Liveness: l.liveness(),
			Silent: l.silentAt(now), Held: l.held.Load() > 0,
		})
	}
	t.mu.Unlock()
	slices.SortFunc(out, func(a, b Status) int {
		return cmp.Or(cmp.Compare(a.Session, b.Session), cmp.Compare(a.Agent, b.Agent))
	})
	return out
}

// Close stops the tracker, ending every lease still held with ErrClosed,
// and waits for its goroutines to exit.
func (t *Tracker) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	left := make([]*Lease, 0, len(t.leases))
	for k, l := range t.leases {
		left = append(left, l)
		delete(t.leases, k)
	}
	t.mu.Unlock()
	t.cancel()
	t.wg.Wait()
	for _, l := range left {
		l.end(ErrClosed)
	}
}

func (t *Tracker) now() int64 { return t.opts.Clock.Now().UnixNano() }

// sweepLoop checks silences every Sweep until nothing is tracked.
func (t *Tracker) sweepLoop() {
	defer t.wg.Done()
	tick := time.NewTicker(t.opts.Sweep)
	defer tick.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-tick.C:
			if !t.sweep() {
				return
			}
		}
	}
}

// sweep marks silent agents stale and reaps those silent too long. It
// reports whether any agent is still tracked; when none is, the caller
// stops sweeping.
func (t *Tracker) sweep() bool {
	now := t.now()
	stale, reap := t.opts.StaleAfter.Nanoseconds(), (t.opts.StaleAfter + t.opts.ReapAfter).Nanoseconds()
	var marked, reaped []*Lease
	t.mu.Lock()
	for k, l := range t.leases {
		if l.held.Load() > 0 {
			continue
		}
		silent := now - l.last.Load()
		switch l.liveness() {
		case domain.Live:
			if silent >= stale && l.state.CompareAndSwap(uint32(domain.Live), uint32(domain.Stale)) {
				marked = append(marked, l)
			}
		case domain.Stale:
			if silent >= reap && l.state.CompareAndSwap(uint32(domain.Stale), uint32(domain.Reaped)) {
				delete(t.leases, k)
				reaped = append(reaped, l)
			}
		case domain.Reaped:
		}
	}
	left := len(t.leases) > 0
	if !left {
		t.sweeping = false
	}
	t.mu.Unlock()
	for _, l := range marked {
		l.publish(domain.Stale, now, l.silentAt(now))
	}
	for _, l := range reaped {
		l.end(ErrReaped)
		l.publish(domain.Reaped, now, l.silentAt(now))
	}
	return left
}

// Lease is one tracked agent's handle.
type Lease struct {
	t      *Tracker
	key    Key
	cancel context.CancelCauseFunc
	last   atomic.Int64  // unix nanoseconds of the last heartbeat
	state  atomic.Uint32 // domain.Liveness
	held   atomic.Int32
	ended  atomic.Bool
	once   sync.Once

	hmu   sync.Mutex
	hooks []func(cause error)
	cause error // set when the lease ends
}

// Key returns the agent the lease tracks.
func (l *Lease) Key() Key { return l.key }

// states maps the stored state back to its Liveness without a narrowing
// conversion; the state only ever holds one of these indexes.
var states = [...]domain.Liveness{domain.Live, domain.Stale, domain.Reaped}

func (l *Lease) liveness() domain.Liveness { return states[l.state.Load()] }

// Beat records a sign of life. A stale agent becomes live again.
func (l *Lease) Beat() {
	if l.ended.Load() {
		return
	}
	now := l.t.now()
	prev := l.last.Swap(now)
	if l.state.Load() == uint32(domain.Stale) && l.state.CompareAndSwap(uint32(domain.Stale), uint32(domain.Live)) {
		l.publish(domain.Live, now, time.Duration(now-prev))
	}
}

// leaseKey finds the lease in the context Register returns.
type leaseKey struct{}

// Hold holds the lease of the agent running under ctx (one Register
// returned, or one derived from it) and returns its release. Code deep
// in an agent's turn, such as a permission prompt, uses it to wait on
// purpose without the agent being reaped. Without a lease it does
// nothing.
func Hold(ctx context.Context) (release func()) {
	if l, ok := ctx.Value(leaseKey{}).(*Lease); ok {
		return l.Hold()
	}
	return func() {}
}

// Hold pauses the clock while the agent waits on purpose, for example
// on the user's answer to a permission prompt. The returned release
// ends the hold with a heartbeat. Holds nest.
func (l *Lease) Hold() (release func()) {
	l.held.Add(1)
	l.Beat()
	var once sync.Once
	return func() {
		once.Do(func() {
			// Beat before letting go, so a sweep in between never sees
			// the silence the hold covered.
			l.Beat()
			l.held.Add(-1)
		})
	}
}

// OnRelease registers fn to run when the lease ends, with the cause
// (ErrDone, ErrReaped or ErrClosed): freeing a mailbox, handling a
// worktree per policy. Hooks run on the goroutine that ends the lease,
// after the agent's context is cancelled, so they must be quick; slow
// cleanup belongs on the governor's pool. Registered after the end, fn
// runs at once.
func (l *Lease) OnRelease(fn func(cause error)) {
	l.hmu.Lock()
	if cause := l.cause; cause != nil {
		l.hmu.Unlock()
		fn(cause)
		return
	}
	l.hooks = append(l.hooks, fn)
	l.hmu.Unlock()
}

// Done ends the lease normally: the agent stops being tracked, its
// context is cancelled with ErrDone and its hooks run. Idempotent; a
// no-op after a reap.
func (l *Lease) Done() {
	l.t.mu.Lock()
	if l.t.leases[l.key] == l {
		delete(l.t.leases, l.key)
	}
	l.t.mu.Unlock()
	l.end(ErrDone)
}

// end cancels the agent's context and runs the release hooks, once.
func (l *Lease) end(cause error) {
	l.once.Do(func() {
		l.ended.Store(true)
		l.cancel(cause)
		l.hmu.Lock()
		hooks := l.hooks
		l.hooks, l.cause = nil, cause
		l.hmu.Unlock()
		for _, h := range hooks {
			h(cause)
		}
	})
}

// publish reports a change at now, after silent without a heartbeat.
func (l *Lease) publish(state domain.Liveness, now int64, silent time.Duration) {
	if l.t.opts.Events == nil {
		return
	}
	l.t.opts.Events.Publish(domain.AgentLivenessChanged{
		Meta:     domain.Meta{At: time.Unix(0, now), Session: l.key.Session, Agent: l.key.Agent},
		Liveness: state,
		Silent:   silent,
	})
}

// silentAt is how long the agent had been quiet at now.
func (l *Lease) silentAt(now int64) time.Duration { return time.Duration(now - l.last.Load()) }
