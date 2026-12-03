package app

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/mw/session"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Stress budgets, from docs/performance.md ("1 000 queued agents, mock
// provider"). They are test assertions, not runtime configuration.
const (
	stressAgents = 1000
	// stressHeapCeiling is the live-heap budget for the whole run.
	stressHeapCeiling = 64 << 20
	// stressGoroutineSlack covers the test's own goroutines (sampler,
	// timers firing) on top of the configured worker cap.
	stressGoroutineSlack = 16
	// stressTokenDelay paces the mock like a fast model while keeping
	// the run short under -race.
	stressTokenDelay = 200 * time.Microsecond
	// stressSampleEvery is how often peaks are sampled.
	stressSampleEvery = 2 * time.Millisecond
)

// peaks samples goroutines and live heap until stopped.
type peaks struct {
	goroutines, heap atomic.Uint64
	stop             chan struct{}
	done             sync.WaitGroup
}

func samplePeaks(m *meter.Meter) *peaks {
	p := &peaks{stop: make(chan struct{})}
	p.done.Go(func() {
		tick := time.NewTicker(stressSampleEvery)
		defer tick.Stop()
		for {
			s := m.Snapshot()
			p.goroutines.Store(max(p.goroutines.Load(), s.Goroutines))
			p.heap.Store(max(p.heap.Load(), s.HeapBytes))
			select {
			case <-p.stop:
				return
			case <-tick.C:
			}
		}
	})
	return p
}

func (p *peaks) finish() {
	close(p.stop)
	p.done.Wait()
}

// TestThousandAgentsStayInBudget runs 1000 agents through the real
// middleware (governor, resilience, session, meter, bus, disk store)
// against the mock provider. Goroutines must stay bounded by the worker
// cap however many agents queue, and the live heap within budget.
func TestThousandAgentsStayInBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	cfg := config.Defaults()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	rt, err := newStack(ctx, cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	model, err := rt.model("")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := rt.startSession(ctx, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	m, gov, provider := rt.meter, rt.gov, rt.provider

	// The runtime starts its GC worker goroutines at the first
	// collection; start them now so the baseline includes them.
	runtime.GC()
	baseline := m.Snapshot().Goroutines
	p := samplePeaks(m)
	var wg sync.WaitGroup
	var failures atomic.Int64
	start := time.Now()
	for i := range stressAgents {
		wg.Add(1)
		agent := domain.NewID[domain.AgentID](fmt.Sprintf("agent-%d", i))
		err := gov.Submit(ctx, func(ctx context.Context) {
			defer wg.Done()
			if err := runAgent(ctx, gov, provider, sess, model, agent); err != nil {
				failures.Add(1)
				t.Errorf("%s: %v", agent, err)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	elapsed := time.Since(start)
	p.finish()

	if failures.Load() > 0 {
		t.Fatalf("%d agents failed", failures.Load())
	}
	_, msgs, err := sess.Transcript(ctx)
	if err != nil || len(msgs) != 2*stressAgents {
		t.Fatalf("transcript has %d messages, want %d (%v)", len(msgs), 2*stressAgents, err)
	}
	snap := m.Snapshot()
	if len(snap.PerAgent) != stressAgents || snap.Usage.OutputTokens == 0 || snap.Cost == 0 {
		t.Fatalf("metering incomplete: %d agents, usage %+v, cost %v", len(snap.PerAgent), snap.Usage, snap.Cost)
	}
	goroutineCeiling := baseline + uint64(cfg.Runtime.Workers) + stressGoroutineSlack
	t.Logf("%d agents in %v: peak %d goroutines (ceiling %d), peak live heap %.1f MiB (ceiling %d MiB)",
		stressAgents, elapsed.Round(time.Millisecond), p.goroutines.Load(), goroutineCeiling,
		float64(p.heap.Load())/(1<<20), stressHeapCeiling>>20)
	if p.goroutines.Load() > goroutineCeiling {
		t.Errorf("peak goroutines %d exceed %d", p.goroutines.Load(), goroutineCeiling)
	}
	if p.heap.Load() > stressHeapCeiling {
		t.Errorf("peak live heap %d exceeds %d", p.heap.Load(), stressHeapCeiling)
	}
}

// runAgent is one agent turn: take a model slot, stream an answer, and
// append the exchange to the session.
func runAgent(ctx context.Context, gov *governor.Governor, p ports.Provider, s *session.Session, model domain.Model, agent domain.AgentID) error {
	release, err := gov.Acquire(ctx, governor.ClassModel, 1)
	if err != nil {
		return err
	}
	defer release()
	prompt := domain.Message{Role: domain.RoleUser, Text: "hello from " + string(agent)}
	var acc domain.Accumulator
	for c, err := range p.Stream(ctx, domain.Request{Model: model.ID, Messages: []domain.Message{prompt}, Effort: domain.EffortMedium}) {
		if err != nil {
			return err
		}
		acc.Add(c)
	}
	return s.Append(ctx, agent, model, prompt, acc.Message(domain.NewID[domain.MessageID](string(agent)), time.Now()))
}
