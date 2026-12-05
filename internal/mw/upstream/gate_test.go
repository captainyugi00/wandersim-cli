package upstream

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// manualClock is a clock tests move by hand.
type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func overloaded() error {
	return &domain.APIError{Status: http.StatusBadGateway, Code: domain.APIUpstreamUnavailable, Message: "down"}
}

func adaptive(clock ports.Clock) *Gate {
	return NewAdaptive(GateOptions{Max: 8, Min: 1, GrowAfter: 2, Shrink: 0.5, ShrinkEvery: time.Second, Clock: clock})
}

// once runs one request through g that ends with outcome.
func once(t *testing.T, g *Gate, outcome error) {
	t.Helper()
	release, err := g.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release(outcome)
}

func TestGateAIMD(t *testing.T) {
	clock := &manualClock{now: time.Unix(0, 0)}
	g := adaptive(clock)
	steps := []struct {
		name    string
		outcome error
		advance time.Duration
		want    int
	}{
		{"502 halves", overloaded(), 0, 4},
		{"a second 502 within shrink_every is the same burst", overloaded(), 0, 4},
		{"503 later halves again", &ports.StatusError{Status: http.StatusServiceUnavailable}, time.Second, 2},
		{"429 halves", &ports.StatusError{Status: http.StatusTooManyRequests}, time.Second, 1},
		{"never below min", overloaded(), time.Second, 1},
		{"one success is not enough", nil, 0, 1},
		{"grow_after successes add one", nil, 0, 2},
		{"a refused key says nothing about load", &domain.APIError{Status: http.StatusUnauthorized, Code: domain.APIInvalidKey}, 0, 2},
		{"a cancelled call says nothing", context.Canceled, 0, 2},
		{"success", nil, 0, 2},
		{"grows again", nil, 0, 3},
	}
	for _, s := range steps {
		clock.advance(s.advance)
		once(t, g, s.outcome)
		if got := g.Limit(); got != s.want {
			t.Fatalf("%s: limit %d, want %d", s.name, got, s.want)
		}
	}
	for range 20 {
		once(t, g, nil)
	}
	if st := g.State(); st.Limit != 8 || st.Max != 8 || st.InFlight != 0 {
		t.Fatalf("grew to %+v, want 8 of 8", st)
	}
}

func TestGateOptionsFromConfig(t *testing.T) {
	cfg := config.Defaults().API
	o := GateOptionsFrom(cfg, nil)
	if o.Max != cfg.MaxConcurrent || o.Min != cfg.Adaptive.Min || o.GrowAfter != cfg.Adaptive.GrowAfter ||
		o.Shrink != cfg.Adaptive.Shrink || o.ShrinkEvery != cfg.Adaptive.ShrinkEvery.Std() {
		t.Fatalf("%+v from %+v", o, cfg)
	}
	if g := NewAdaptive(o); g.Limit() != cfg.MaxConcurrent {
		t.Fatalf("starts at %d", g.Limit())
	}
}

// TestGateShrinkHoldsBackNewRequests: a shrunk limit never cuts the
// requests in flight; it admits new ones only once enough have ended.
func TestGateShrinkHoldsBackNewRequests(t *testing.T) {
	g := adaptive(&manualClock{now: time.Unix(0, 0)})
	releases := make([]func(error), 8)
	for i := range releases {
		r, err := g.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		releases[i] = r
	}
	releases[0](overloaded()) // limit 4, 7 in flight
	got := make(chan func(error), 1)
	go func() {
		r, err := g.Acquire(context.Background())
		if err != nil {
			t.Error(err)
		}
		got <- r
	}()
	waitFor(t, func() bool { return g.State().Waiting == 1 })
	for _, r := range releases[1:4] { // 4 in flight: still at the limit
		r(errors.New("other"))
	}
	select {
	case <-got:
		t.Fatal("admitted past the shrunk limit")
	case <-time.After(20 * time.Millisecond):
	}
	releases[4](errors.New("other")) // 3 in flight: room for one
	r := <-got
	r(nil)
	for _, r := range releases[5:] {
		r(nil)
	}
	if st := g.State(); st.InFlight != 0 || st.Waiting != 0 {
		t.Fatalf("left %+v", st)
	}
}

// TestGateAdaptsUnderLoad hammers the gate from many goroutines with a
// mix of outcomes, some callers giving up while queued, under -race:
// every caller ends, no slot leaks, and the limit stays in bounds.
func TestGateAdaptsUnderLoad(t *testing.T) {
	g := NewAdaptive(GateOptions{Max: 8, Min: 1, GrowAfter: 3, Shrink: 0.5, ShrinkEvery: time.Millisecond})
	var inFlight, over atomic.Int64
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			ctx := context.Background()
			if i%7 == 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Duration(rand.N(3))*time.Millisecond)
				defer cancel()
			}
			release, err := g.Acquire(ctx)
			if err != nil {
				return
			}
			n := inFlight.Add(1)
			if n > int64(g.o.Max) {
				over.Add(1)
			}
			time.Sleep(time.Duration(rand.N(200)) * time.Microsecond)
			inFlight.Add(-1)
			var outcome error
			if i%3 == 0 {
				outcome = overloaded()
			}
			release(outcome)
			release(outcome) // idempotent
		})
	}
	wg.Wait()
	st := g.State()
	if over.Load() > 0 || st.InFlight != 0 || st.Waiting != 0 || st.Limit < 1 || st.Limit > 8 {
		t.Fatalf("over %d, state %+v", over.Load(), st)
	}
	if g.Peak() > 8 {
		t.Fatalf("peak %d", g.Peak())
	}
}

// TestGateCancelledWaiterLeavesTheQueue: a waiter whose context ends
// leaves with its cause, and the queue behind it moves on.
func TestGateCancelledWaiterLeavesTheQueue(t *testing.T) {
	g := NewGate(1)
	release, err := g.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	why := errors.New("cancelled by the user")
	ctx, cancel := context.WithCancelCause(context.Background())
	gave := make(chan error, 1)
	go func() {
		_, err := g.Acquire(ctx)
		gave <- err
	}()
	next := make(chan func(error), 1)
	waitFor(t, func() bool { return g.State().Waiting == 1 })
	go func() {
		r, err := g.Acquire(context.Background())
		if err != nil {
			t.Error(err)
		}
		next <- r
	}()
	waitFor(t, func() bool { return g.State().Waiting == 2 })
	cancel(why)
	if err := <-gave; !errors.Is(err, why) {
		t.Fatalf("err %v, want the cause", err)
	}
	release(nil)
	(<-next)(nil)
	if st := g.State(); st.InFlight != 0 || st.Waiting != 0 {
		t.Fatalf("left %+v", st)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
