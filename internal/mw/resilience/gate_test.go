package resilience

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// gateProbe is a Gate that waits before admitting and counts slots.
type gateProbe struct {
	wait            time.Duration
	acquired, inUse atomic.Int64
}

func (g *gateProbe) acquire(ctx context.Context) (func(error), error) {
	t := time.NewTimer(g.wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
	}
	g.acquired.Add(1)
	g.inUse.Add(1)
	return func(error) { g.inUse.Add(-1) }, nil
}

// TestGateWaitIsNotAStall: queueing for a slot longer than the
// first-byte timeout must not count as a silent upstream.
func TestGateWaitIsNotAStall(t *testing.T) {
	f := &fake{attempts: [][]step{{text("ok"), done()}}}
	cfg := testConfig()
	cfg.FirstByteTimeout = config.Duration(10 * time.Millisecond)
	p, _ := wrap(f, cfg)
	g := &gateProbe{wait: 50 * time.Millisecond}
	p.deps.Gate = g.acquire
	r := drain(p, ask)
	if r.err != nil || r.text != "ok" || len(r.reconnects) != 0 {
		t.Fatalf("%+v", r)
	}
	if g.acquired.Load() != 1 || g.inUse.Load() != 0 {
		t.Fatalf("acquired %d in use %d", g.acquired.Load(), g.inUse.Load())
	}
}

// TestGateIsReleasedBetweenTries: no slot is held while backing off.
func TestGateIsReleasedBetweenTries(t *testing.T) {
	f := &fake{attempts: [][]step{{fail(status(http.StatusServiceUnavailable))}, {text("ok"), done()}}}
	p, _ := wrap(f, testConfig())
	g := &gateProbe{}
	p.deps.Gate = g.acquire
	sleep := p.deps.Sleep
	heldWhileSleeping := false
	p.deps.Sleep = func(ctx context.Context, d time.Duration) error {
		heldWhileSleeping = heldWhileSleeping || g.inUse.Load() != 0
		return sleep(ctx, d)
	}
	r := drain(p, ask)
	if r.err != nil || r.text != "ok" || g.acquired.Load() != 2 || g.inUse.Load() != 0 || heldWhileSleeping {
		t.Fatalf("%+v acquired %d held while sleeping %v", r, g.acquired.Load(), heldWhileSleeping)
	}
}

// TestGateCancelledWhileWaiting ends the call with the context's error
// and never reaches the upstream.
func TestGateCancelledWhileWaiting(t *testing.T) {
	f := &fake{attempts: [][]step{{text("never"), done()}}}
	p, _ := wrap(f, testConfig())
	p.deps.Gate = (&gateProbe{wait: time.Hour}).acquire
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	var err error
	for _, e := range p.Stream(ctx, ask) {
		err = e
	}
	if !errors.Is(err, context.DeadlineExceeded) || len(f.reqs) != 0 {
		t.Fatalf("err %v reqs %d", err, len(f.reqs))
	}
	if _, err := p.Models(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("models: %v", err)
	}
}
