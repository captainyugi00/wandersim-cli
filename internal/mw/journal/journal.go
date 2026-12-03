// Package journal keeps the most recent runtime events in a fixed ring,
// so agents (read_events) and late joiners can catch up on what happened
// without the bus holding history. Memory is bounded by the ring size.
package journal

import (
	"context"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

// Entry is one recorded event and its sequence number, which grows by
// one per event from 1.
type Entry struct {
	Seq   uint64
	Event domain.Event
}

// Journal is a ring of the last Size events.
type Journal struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu   sync.Mutex
	ring []Entry
	seq  uint64 // sequence of the newest entry
}

// New returns a journal that keeps the last size events.
func New(size int) *Journal {
	ctx, cancel := context.WithCancel(context.Background())
	return &Journal{ctx: ctx, cancel: cancel, ring: make([]Entry, max(1, size))}
}

// Record appends e, overwriting the oldest entry when full.
func (j *Journal) Record(e domain.Event) {
	j.mu.Lock()
	j.seq++
	j.ring[j.seq%uint64(len(j.ring))] = Entry{Seq: j.seq, Event: e}
	j.mu.Unlock()
}

// Follow records every event from events until it closes or the journal
// closes.
func (j *Journal) Follow(events <-chan domain.Event) {
	j.wg.Go(func() { bus.Drain(events, j.ctx.Done(), j.Record) })
}

// Close stops following and waits.
func (j *Journal) Close() {
	j.cancel()
	j.wg.Wait()
}

// Since returns up to limit of the newest kept entries after seq that
// keep accepts, oldest first, and the newest sequence recorded so far
// (the cursor for the next call). A nil keep accepts every event.
func (j *Journal) Since(seq uint64, limit int, keep func(domain.Event) bool) ([]Entry, uint64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []Entry
	size := uint64(len(j.ring))
	for s := j.seq; s > seq && s > 0 && j.seq-s < size && len(out) < limit; s-- {
		e := j.ring[s%size]
		if keep == nil || keep(e.Event) {
			out = append(out, e)
		}
	}
	slices.Reverse(out)
	return out, j.seq
}
