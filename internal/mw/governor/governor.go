// Package governor rations every resource agents use: concurrency per
// resource class, a shared memory budget, and a lazily started worker
// pool. Thousands of agents therefore cost a bounded number of busy
// goroutines and bytes, and the numbers are always measurable.
package governor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/semaphore"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// Errors.
var (
	ErrOverBudget = errors.New("governor: request exceeds the memory budget")
	ErrBadClass   = errors.New("governor: unknown resource class")
	ErrBadWeight  = errors.New("governor: weight must be positive and within capacity")
)

// Release returns what an Acquire or Reserve took. Calling it more than
// once is a no-op.
type Release func()

// gate rations one resource with a weighted semaphore and counts usage.
type gate struct {
	sem      *semaphore.Weighted
	capacity int64
	inFlight atomic.Int64
	waiting  atomic.Int64
}

func newGate(capacity int64) *gate {
	return &gate{sem: semaphore.NewWeighted(capacity), capacity: capacity}
}

func (g *gate) acquire(ctx context.Context, n int64) (Release, error) {
	g.waiting.Add(1)
	err := g.sem.Acquire(ctx, n)
	g.waiting.Add(-1)
	if err != nil {
		return nil, err
	}
	g.inFlight.Add(n)
	var once sync.Once
	return func() {
		once.Do(func() {
			g.inFlight.Add(-n)
			g.sem.Release(n)
		})
	}, nil
}

// Governor is the single rationing point of the middleware.
type Governor struct {
	gates  []*gate // indexed by Class
	memory *gate
	pool   *Pool
}

// New builds a governor from the runtime config. Its pool's workers run
// under ctx; cancel ctx or call Close to stop them.
func New(ctx context.Context, cfg config.Runtime, onPanic PanicHandler) *Governor {
	g := &Governor{
		memory: newGate(cfg.MemoryBudget.Int64()),
		pool:   NewPool(ctx, PoolOptions{Max: cfg.Workers, Queue: cfg.Queue, Idle: cfg.WorkerIdle.Std(), OnPanic: onPanic}),
	}
	for _, c := range Classes() {
		g.gates = append(g.gates, newGate(int64(slots(cfg.Slots, c))))
	}
	return g
}

func (g *Governor) gate(c Class) (*gate, error) {
	if int(c) >= len(g.gates) {
		return nil, fmt.Errorf("%w: %d", ErrBadClass, c)
	}
	return g.gates[c], nil
}

// Acquire takes n slots of class c, waiting until they are free or ctx
// ends.
func (g *Governor) Acquire(ctx context.Context, c Class, n int64) (Release, error) {
	gt, err := g.gate(c)
	if err != nil {
		return nil, err
	}
	if n <= 0 || n > gt.capacity {
		return nil, fmt.Errorf("%w: %d of %d %s slots", ErrBadWeight, n, gt.capacity, c)
	}
	return gt.acquire(ctx, n)
}

// Reserve takes bytes from the memory budget, waiting until enough is
// free. A request larger than the whole budget fails immediately.
func (g *Governor) Reserve(ctx context.Context, bytes int64) (Release, error) {
	if bytes <= 0 {
		return func() {}, nil
	}
	if bytes > g.memory.capacity {
		return nil, fmt.Errorf("%w: %d > %d bytes", ErrOverBudget, bytes, g.memory.capacity)
	}
	return g.memory.acquire(ctx, bytes)
}

// Do runs fn while holding one slot of class c.
func (g *Governor) Do(ctx context.Context, c Class, fn func(context.Context) error) error {
	release, err := g.Acquire(ctx, c, 1)
	if err != nil {
		return err
	}
	defer release()
	return fn(ctx)
}

// Submit queues a task for the worker pool.
func (g *Governor) Submit(ctx context.Context, t Task) error { return g.pool.Submit(ctx, t) }

// Close stops the pool and waits for its workers to exit.
func (g *Governor) Close() { g.pool.Close() }

// Usage is one gate's state.
type Usage struct {
	Capacity int64
	InFlight int64
	Waiting  int64
}

// Snapshot is a point-in-time view of everything the governor rations.
type Snapshot struct {
	Classes map[Class]Usage
	Memory  Usage
	Pool    PoolStats
}

// Snapshot reports current usage. It takes no locks.
func (g *Governor) Snapshot() Snapshot {
	s := Snapshot{Classes: make(map[Class]Usage, len(g.gates)), Memory: g.memory.usage(), Pool: g.pool.Stats()}
	for i, gt := range g.gates {
		s.Classes[Class(i)] = gt.usage()
	}
	return s
}

func (g *gate) usage() Usage {
	return Usage{Capacity: g.capacity, InFlight: g.inFlight.Load(), Waiting: g.waiting.Load()}
}
