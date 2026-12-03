package liveness

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	testSweep = time.Millisecond
	testStale = time.Minute
	testReap  = 2 * time.Minute
	waitFor   = 5 * time.Second
	session   = domain.SessionID("s1")
	agent     = domain.AgentID("a1")
)

// clock is a settable clock.
type clock struct{ ns atomic.Int64 }

func (c *clock) Now() time.Time          { return time.Unix(0, c.ns.Load()) }
func (c *clock) advance(d time.Duration) { c.ns.Add(int64(d)) }

// events collects published events.
type events struct{ c chan domain.Event }

func (e events) Publish(ev domain.Event) int { e.c <- ev; return 1 }

func newTracker(t *testing.T) (*Tracker, *clock, events) {
	t.Helper()
	clk, ev := &clock{}, events{c: make(chan domain.Event, 64)}
	clk.ns.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	tr := New(Options{Sweep: testSweep, StaleAfter: testStale, ReapAfter: testReap, Clock: clk, Events: ev})
	t.Cleanup(tr.Close)
	return tr, clk, ev
}

func next(t *testing.T, ev events) domain.AgentLivenessChanged {
	t.Helper()
	select {
	case e := <-ev.c:
		l, ok := e.(domain.AgentLivenessChanged)
		if !ok {
			t.Fatalf("event = %T", e)
		}
		return l
	case <-time.After(waitFor):
		t.Fatal("no liveness event")
	}
	return domain.AgentLivenessChanged{}
}

func none(t *testing.T, ev events) {
	t.Helper()
	select {
	case e := <-ev.c:
		t.Fatalf("unexpected event %+v", e)
	case <-time.After(20 * testSweep):
	}
}

// A hung agent is marked stale, then reaped: its context is cancelled,
// its hooks run, its goroutine exits and it is no longer tracked.
func TestHungAgentIsMarkedStaleThenReaped(t *testing.T) {
	tr, clk, ev := newTracker(t)
	ctx, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	var hook atomic.Value
	lease.OnRelease(func(cause error) { hook.Store(cause) })
	var wg sync.WaitGroup
	wg.Go(func() { <-ctx.Done() }) // the hung agent
	defer wg.Wait()

	clk.advance(testStale)
	if e := next(t, ev); e.Liveness != domain.Stale || e.Agent != agent || e.Session != session || e.Silent != testStale {
		t.Fatalf("stale event = %+v", e)
	}
	if ctx.Err() != nil {
		t.Fatal("a stale agent must keep running")
	}
	if got := tr.Agents(); len(got) != 1 || got[0].Liveness != domain.Stale {
		t.Fatalf("agents = %+v", got)
	}
	clk.advance(testReap)
	if e := next(t, ev); e.Liveness != domain.Reaped || e.Silent != testStale+testReap {
		t.Fatalf("reap event = %+v", e)
	}
	if !errors.Is(context.Cause(ctx), ErrReaped) {
		t.Fatalf("cause = %v", context.Cause(ctx))
	}
	if cause, _ := hook.Load().(error); !errors.Is(cause, ErrReaped) {
		t.Fatalf("hook cause = %v", cause)
	}
	if got := tr.Agents(); len(got) != 0 {
		t.Fatalf("reaped agent still tracked: %+v", got)
	}
	lease.Beat() // a late beat from a reaped agent changes nothing
	none(t, ev)
}

func TestBeatRecoversAStaleAgent(t *testing.T) {
	tr, clk, ev := newTracker(t)
	_, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Done()
	clk.advance(testStale)
	if e := next(t, ev); e.Liveness != domain.Stale {
		t.Fatalf("event = %+v", e)
	}
	clk.advance(time.Second)
	lease.Beat()
	if e := next(t, ev); e.Liveness != domain.Live || e.Silent != testStale+time.Second {
		t.Fatalf("recovery event = %+v", e)
	}
	clk.advance(testStale - time.Second)
	none(t, ev)
}

func TestHoldPausesTheClock(t *testing.T) {
	tr, clk, ev := newTracker(t)
	_, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Done()
	release := lease.Hold()
	clk.advance(testStale + testReap)
	none(t, ev)
	if got := tr.Agents(); len(got) != 1 || !got[0].Held {
		t.Fatalf("agents = %+v", got)
	}
	release()
	release() // idempotent
	clk.advance(testStale - time.Second)
	none(t, ev)
}

// TestHoldFromContext: code running under the agent's context holds its
// lease without being handed it; elsewhere Hold does nothing.
func TestHoldFromContext(t *testing.T) {
	tr, _, _ := newTracker(t)
	ctx, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Done()
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	release := Hold(inner)
	if got := tr.Agents(); len(got) != 1 || !got[0].Held {
		t.Fatalf("agents = %+v", got)
	}
	release()
	if got := tr.Agents(); got[0].Held {
		t.Fatalf("released: %+v", got)
	}
	Hold(context.Background())()
}

func TestObserveTreatsEventsAsHeartbeats(t *testing.T) {
	tr, clk, ev := newTracker(t)
	ctx, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	meta := domain.Meta{Session: session, Agent: agent}
	clk.advance(testStale - time.Second)
	tr.Observe(domain.AgentStreamed{Meta: meta})
	tr.Observe(domain.AgentLivenessChanged{Meta: meta})                 // own events are not heartbeats
	tr.Observe(domain.AgentStreamed{Meta: domain.Meta{Agent: "other"}}) // untracked: ignored
	clk.advance(testStale - time.Second)
	none(t, ev)

	var hook atomic.Value
	lease.OnRelease(func(cause error) { hook.Store(cause) })
	tr.Observe(domain.AgentStatusChanged{Meta: meta, Status: domain.AgentDone})
	if !errors.Is(context.Cause(ctx), ErrDone) {
		t.Fatalf("cause = %v", context.Cause(ctx))
	}
	if cause, _ := hook.Load().(error); !errors.Is(cause, ErrDone) {
		t.Fatalf("hook cause = %v", cause)
	}
	if len(tr.Agents()) != 0 {
		t.Fatal("finished agent still tracked")
	}
	var late error
	lease.OnRelease(func(cause error) { late = cause })
	if !errors.Is(late, ErrDone) {
		t.Fatalf("hook added after the end must run at once, got %v", late)
	}
	lease.Done() // idempotent
}

func TestFollowSubscribesToTheBus(t *testing.T) {
	tr, clk, ev := newTracker(t)
	b := bus.New[domain.Event]()
	defer b.Close()
	sub, err := b.Subscribe(8, nil)
	if err != nil {
		t.Fatal(err)
	}
	tr.Follow(sub.C())
	ctx, _, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	b.Publish(domain.AgentStatusChanged{Meta: domain.Meta{Session: session, Agent: agent}, Status: domain.AgentFailed})
	select {
	case <-ctx.Done():
	case <-time.After(waitFor):
		t.Fatal("a terminal status on the bus must end the lease")
	}
	clk.advance(testStale + testReap)
	none(t, ev)
}

func TestRegisterAndClose(t *testing.T) {
	clk := &clock{}
	tr := New(Options{Sweep: testSweep, StaleAfter: testStale, ReapAfter: testReap, Clock: clk})
	ctx, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tr.Register(context.Background(), session, agent); !errors.Is(err, ErrTracked) {
		t.Fatalf("err = %v", err)
	}
	if _, other, err := tr.Register(context.Background(), "s2", agent); err != nil {
		t.Fatalf("same agent in another session: %v", err)
	} else if other.Key() != (Key{Session: "s2", Agent: agent}) {
		t.Fatalf("key = %+v", other.Key())
	}
	var hook atomic.Value
	lease.OnRelease(func(cause error) { hook.Store(cause) })
	tr.Close()
	tr.Close()
	if !errors.Is(context.Cause(ctx), ErrClosed) {
		t.Fatalf("cause = %v", context.Cause(ctx))
	}
	if cause, _ := hook.Load().(error); !errors.Is(cause, ErrClosed) {
		t.Fatalf("hook cause = %v", cause)
	}
	if _, _, err := tr.Register(context.Background(), session, "a2"); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}

// The sweeper only runs while something is tracked.
func TestSweeperStopsWhenNothingIsTracked(t *testing.T) {
	tr, _, _ := newTracker(t)
	_, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		t.Fatal(err)
	}
	lease.Done()
	deadline := time.Now().Add(waitFor)
	for {
		tr.mu.Lock()
		running := tr.sweeping
		tr.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sweeper still running with nothing tracked")
		}
		time.Sleep(testSweep)
	}
	if _, again, err := tr.Register(context.Background(), session, agent); err != nil {
		t.Fatal(err)
	} else {
		again.Done()
	}
}

func TestOptionsFrom(t *testing.T) {
	cfg := config.Defaults().Liveness
	o := OptionsFrom(cfg, &clock{}, nil)
	if o.Sweep != cfg.Sweep.Std() || o.StaleAfter != cfg.StaleAfter.Std() || o.ReapAfter != cfg.ReapAfter.Std() {
		t.Fatalf("options = %+v", o)
	}
}

// BenchmarkBeat is the cost of one heartbeat.
func BenchmarkBeat(b *testing.B) {
	tr := New(Options{Sweep: time.Hour, StaleAfter: time.Hour, ReapAfter: time.Hour, Clock: &clock{}})
	defer tr.Close()
	_, lease, err := tr.Register(context.Background(), session, agent)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		lease.Beat()
	}
}

// BenchmarkSweep10k is one sweep over 10 000 tracked, live agents.
func BenchmarkSweep10k(b *testing.B) {
	const agents = 10_000
	tr := New(Options{Sweep: time.Hour, StaleAfter: time.Hour, ReapAfter: time.Hour, Clock: &clock{}})
	defer tr.Close()
	for i := range agents {
		if _, _, err := tr.Register(context.Background(), session, domain.AgentID(fmt.Sprint(i))); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		tr.sweep()
	}
}
