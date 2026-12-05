package governor

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ErrPoolClosed is returned when submitting to a closed pool.
var ErrPoolClosed = errors.New("governor: pool closed")

// Task is a unit of work. ctx is cancelled when the pool closes.
type Task func(ctx context.Context)

// PanicHandler receives a task's recovered panic value. The pool keeps
// running; a nil handler discards the value.
type PanicHandler func(recovered any)

// PoolOptions configures a Pool.
type PoolOptions struct {
	Max     int
	Queue   int
	Idle    time.Duration
	OnPanic PanicHandler
}

// Pool runs tasks on at most Max workers. Workers start when tasks
// arrive and exit after Idle without work, so an idle CLI holds no
// worker goroutines.
type Pool struct {
	opts    PoolOptions
	queue   chan Task
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	workers atomic.Int64
	busy    atomic.Int64
	// queued counts tasks submitted but not yet picked up by a worker.
	queued  atomic.Int64
	done    atomic.Uint64
	panics  atomic.Uint64
	closeMu sync.RWMutex
	closed  bool
}

// NewPool returns a pool whose tasks run under a child of ctx.
func NewPool(ctx context.Context, opts PoolOptions) *Pool {
	c, cancel := context.WithCancel(ctx)
	return &Pool{opts: opts, queue: make(chan Task, opts.Queue), ctx: c, cancel: cancel}
}

// Submit queues t, waiting while the queue is full (backpressure) until
// ctx ends or the pool closes.
func (p *Pool) Submit(ctx context.Context, t Task) error {
	p.closeMu.RLock()
	defer p.closeMu.RUnlock()
	if p.closed {
		return ErrPoolClosed
	}
	p.queued.Add(1)
	select {
	case p.queue <- t:
		p.spawnIfNeeded()
		return nil
	case <-ctx.Done():
		p.queued.Add(-1)
		return ctx.Err()
	case <-p.ctx.Done():
		p.queued.Add(-1)
		return ErrPoolClosed
	}
}

// spawnIfNeeded starts a worker while the tasks waiting outnumber the
// idle workers and the cap allows. Idle is counted from tasks queued
// rather than from busy workers alone: a worker that has not yet picked
// up the last task looks idle, and trusting it would leave a burst of
// tasks queued behind one long-running worker.
func (p *Pool) spawnIfNeeded() {
	for {
		w := p.workers.Load()
		if w >= int64(p.opts.Max) || p.busy.Load()+p.queued.Load() <= w {
			return
		}
		if p.workers.CompareAndSwap(w, w+1) {
			p.wg.Add(1)
			go p.work()
			return
		}
	}
}

func (p *Pool) work() {
	defer p.wg.Done()
	idle := time.NewTimer(p.opts.Idle)
	defer idle.Stop()
	for {
		select {
		case t := <-p.queue:
			p.run(t)
			idle.Reset(p.opts.Idle)
		case <-idle.C:
			p.workers.Add(-1)
			// A task may have arrived while this worker was deciding to
			// leave; make sure someone picks it up.
			if len(p.queue) > 0 {
				p.spawnIfNeeded()
			}
			return
		case <-p.ctx.Done():
			p.workers.Add(-1)
			return
		}
	}
}

func (p *Pool) run(t Task) {
	// Busy before no longer queued: the pair never undercounts, so a
	// concurrent Submit never skips a spawn it needs.
	p.busy.Add(1)
	p.queued.Add(-1)
	defer func() {
		p.busy.Add(-1)
		p.done.Add(1)
		if r := recover(); r != nil {
			p.panics.Add(1)
			if p.opts.OnPanic != nil {
				p.opts.OnPanic(r)
			}
		}
	}()
	t(p.ctx)
}

// Close stops accepting tasks, cancels running ones and waits for every
// worker to exit. Queued tasks that never started are dropped.
func (p *Pool) Close() {
	// Cancel first: a Submit blocked on a full queue holds the read lock
	// and returns only once the pool context ends.
	p.cancel()
	p.closeMu.Lock()
	p.closed = true
	p.closeMu.Unlock()
	p.wg.Wait()
}

// PoolStats is a point-in-time view of the pool.
type PoolStats struct {
	Max     int
	Workers int64
	Busy    int64
	Queued  int
	Done    uint64
	Panics  uint64
}

// Stats reports the pool's state.
func (p *Pool) Stats() PoolStats {
	return PoolStats{
		Max: p.opts.Max, Workers: p.workers.Load(), Busy: p.busy.Load(),
		Queued: len(p.queue), Done: p.done.Load(), Panics: p.panics.Load(),
	}
}
