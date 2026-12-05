package governor

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	testIdle    = 20 * time.Millisecond
	testWorkers = 8
	testSlots   = 3
)

func testConfig() config.Runtime {
	return config.Runtime{
		Workers: testWorkers, Queue: 64, WorkerIdle: config.Duration(testIdle),
		Slots:        config.Slots{CPU: testSlots, FS: testSlots, Net: testSlots, Model: testSlots},
		MemoryBudget: 1 * config.KiB,
	}
}

func newGov(t *testing.T) *Governor {
	t.Helper()
	g := New(context.Background(), testConfig(), nil)
	t.Cleanup(g.Close)
	return g
}

// peak records the highest concurrency observed.
type peak struct{ cur, max atomic.Int64 }

func (p *peak) enter() {
	n := p.cur.Add(1)
	for {
		m := p.max.Load()
		if n <= m || p.max.CompareAndSwap(m, n) {
			return
		}
	}
}
func (p *peak) leave() { p.cur.Add(-1) }

func TestClassSlotsBoundConcurrency(t *testing.T) {
	g := newGov(t)
	var p peak
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			_ = g.Do(context.Background(), ClassNet, func(context.Context) error {
				p.enter()
				time.Sleep(time.Millisecond)
				p.leave()
				return nil
			})
		})
	}
	wg.Wait()
	if m := p.max.Load(); m > testSlots || m == 0 {
		t.Fatalf("peak concurrency %d, want 1..%d", m, testSlots)
	}
	if u := g.Snapshot().Classes[ClassNet]; u.InFlight != 0 || u.Waiting != 0 || u.Capacity != testSlots {
		t.Fatalf("usage after = %+v", u)
	}
}

func TestAcquireCancelWhileWaiting(t *testing.T) {
	g := newGov(t)
	release, err := g.Acquire(context.Background(), ClassCPU, testSlots)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := g.Acquire(ctx, ClassCPU, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if u := g.Snapshot().Classes[ClassCPU]; u.Waiting != 0 || u.InFlight != testSlots {
		t.Fatalf("usage = %+v", u)
	}
	release()
	release() // idempotent
	if u := g.Snapshot().Classes[ClassCPU]; u.InFlight != 0 {
		t.Fatalf("double release corrupted counts: %+v", u)
	}
}

func TestAcquireValidation(t *testing.T) {
	g := newGov(t)
	if _, err := g.Acquire(context.Background(), Class(99), 1); !errors.Is(err, ErrBadClass) {
		t.Fatalf("err = %v", err)
	}
	for _, n := range []int64{0, testSlots + 1} {
		if _, err := g.Acquire(context.Background(), ClassFS, n); !errors.Is(err, ErrBadWeight) {
			t.Fatalf("n=%d err = %v", n, err)
		}
	}
}

func TestMemoryBudget(t *testing.T) {
	g := newGov(t)
	budget := (1 * config.KiB).Int64()
	if _, err := g.Reserve(context.Background(), budget+1); !errors.Is(err, ErrOverBudget) {
		t.Fatalf("err = %v", err)
	}
	release, err := g.Reserve(context.Background(), budget)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := g.Reserve(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("budget not enforced: %v", err)
	}
	release()
	if g.Snapshot().Memory.InFlight != 0 {
		t.Fatal("memory not released")
	}
	noop, err := g.Reserve(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	noop()
}

func TestDoPropagatesError(t *testing.T) {
	want := errors.New("boom")
	if err := newGov(t).Do(context.Background(), ClassCPU, func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
}

// 10 000 tasks must run on at most Max workers and all complete.
func TestPoolBoundsWorkers(t *testing.T) {
	const tasks = 10_000
	pool := NewPool(context.Background(), PoolOptions{Max: testWorkers, Queue: 128, Idle: testIdle})
	defer pool.Close()
	var p peak
	var wg sync.WaitGroup
	wg.Add(tasks)
	for range tasks {
		if err := pool.Submit(context.Background(), func(context.Context) {
			p.enter()
			p.leave()
			wg.Done()
		}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	// wg.Done runs inside the task; the pool counts it as done just after.
	deadline := time.Now().Add(time.Second)
	for pool.Stats().Done != tasks && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if m := p.max.Load(); m > testWorkers {
		t.Fatalf("peak %d > %d workers", m, testWorkers)
	}
	if s := pool.Stats(); s.Done != tasks || s.Workers > testWorkers {
		t.Fatalf("stats = %+v", s)
	}
}

// Idle workers exit, so an idle pool holds no goroutines.
func TestPoolWorkersExitWhenIdle(t *testing.T) {
	pool := NewPool(context.Background(), PoolOptions{Max: testWorkers, Queue: 8, Idle: testIdle})
	defer pool.Close()
	done := make(chan struct{})
	if err := pool.Submit(context.Background(), func(context.Context) { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	deadline := time.Now().Add(time.Second)
	for pool.Stats().Workers != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("workers still alive: %+v", pool.Stats())
		}
		time.Sleep(testIdle)
	}
}

func TestPoolRecoversPanics(t *testing.T) {
	var got atomic.Value
	pool := NewPool(context.Background(), PoolOptions{Max: 1, Queue: 4, Idle: testIdle, OnPanic: func(r any) { got.Store(r) }})
	defer pool.Close()
	done := make(chan struct{})
	_ = pool.Submit(context.Background(), func(context.Context) { panic("task blew up") })
	_ = pool.Submit(context.Background(), func(context.Context) { close(done) })
	<-done
	if got.Load() != "task blew up" || pool.Stats().Panics != 1 {
		t.Fatalf("panic not reported: %v %+v", got.Load(), pool.Stats())
	}
}

func TestPoolCloseCancelsAndRejects(t *testing.T) {
	pool := NewPool(context.Background(), PoolOptions{Max: 1, Queue: 1, Idle: time.Minute})
	started := make(chan struct{})
	_ = pool.Submit(context.Background(), func(ctx context.Context) {
		close(started)
		<-ctx.Done()
	})
	<-started
	_ = pool.Submit(context.Background(), func(context.Context) {}) // fills the queue
	blocked := make(chan error, 1)
	go func() { blocked <- pool.Submit(context.Background(), func(context.Context) {}) }()
	time.Sleep(testIdle)
	pool.Close() // must not deadlock with the blocked submitter
	if err := <-blocked; !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("blocked submit err = %v", err)
	}
	if err := pool.Submit(context.Background(), func(context.Context) {}); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("err = %v", err)
	}
	pool.Close()
}

func TestClassNames(t *testing.T) {
	if ClassModel.String() != "model" || len(Classes()) != 4 {
		t.Fatal("class enum")
	}
}

func BenchmarkAcquireRelease(b *testing.B) {
	g := New(context.Background(), testConfig(), nil)
	defer g.Close()
	ctx := context.Background()
	b.ReportAllocs()
	for range b.N {
		release, _ := g.Acquire(ctx, ClassCPU, 1)
		release()
	}
}

func BenchmarkPoolSubmit(b *testing.B) {
	pool := NewPool(context.Background(), PoolOptions{Max: testWorkers, Queue: 1024, Idle: time.Second})
	defer pool.Close()
	var wg sync.WaitGroup
	b.ReportAllocs()
	wg.Add(b.N)
	for range b.N {
		_ = pool.Submit(context.Background(), func(context.Context) { wg.Done() })
	}
	wg.Wait()
}

// A burst of long tasks runs side by side: a worker that has not yet
// picked up a task must not count as idle and leave the rest queued.
func TestPoolRunsABurstConcurrently(t *testing.T) {
	pool := NewPool(context.Background(), PoolOptions{Max: testWorkers, Queue: 64, Idle: testIdle})
	defer pool.Close()
	var started sync.WaitGroup
	started.Add(testWorkers)
	all := make(chan struct{})
	for range testWorkers {
		if err := pool.Submit(context.Background(), func(ctx context.Context) {
			started.Done()
			select {
			case <-all:
			case <-ctx.Done():
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	ok := make(chan struct{})
	go func() { started.Wait(); close(ok) }()
	select {
	case <-ok:
		close(all)
	case <-time.After(5 * time.Second):
		workers := pool.Stats().Workers
		close(all)
		<-ok
		t.Fatalf("burst ran on %d workers, want %d", workers, testWorkers)
	}
}
