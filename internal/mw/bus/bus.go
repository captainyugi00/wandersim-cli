// Package bus fans typed events out to subscribers in real time.
//
// Publishing never blocks. Each subscriber owns a bounded channel; when a
// slow subscriber's channel is full the event is counted as missed for
// that subscriber instead of stalling the publisher or growing memory.
// Consumers that must not lose state check Missed and resync from the
// authoritative source (agent or session state).
package bus

import (
	"errors"
	"sync"
	"sync/atomic"
)

// ErrClosed is returned when subscribing to a closed bus.
var ErrClosed = errors.New("bus: closed")

// ErrBadBuffer is returned for a non-positive subscriber buffer.
var ErrBadBuffer = errors.New("bus: buffer must be positive")

// Filter selects the events a subscriber receives. A nil filter accepts
// every event.
type Filter[E any] func(E) bool

// Bus is a typed publish/subscribe hub.
type Bus[E any] struct {
	mu     sync.RWMutex
	subs   map[uint64]*Subscription[E]
	nextID uint64
	closed bool

	published atomic.Uint64
	missed    atomic.Uint64
}

// New returns an empty bus.
func New[E any]() *Bus[E] {
	return &Bus[E]{subs: make(map[uint64]*Subscription[E])}
}

// Subscription receives events on C until Close or the bus closes.
type Subscription[E any] struct {
	c      chan E
	id     uint64
	bus    *Bus[E]
	filter Filter[E]
	missed atomic.Uint64
	once   sync.Once
}

// C is the subscriber's event stream. It is closed when the subscription
// or the bus closes.
func (s *Subscription[E]) C() <-chan E { return s.c }

// Missed returns and resets the number of events dropped for this
// subscriber since the last call. Non-zero means the consumer must resync.
func (s *Subscription[E]) Missed() uint64 { return s.missed.Swap(0) }

// Close unsubscribes and closes C. It is safe to call more than once.
func (s *Subscription[E]) Close() {
	s.bus.mu.Lock()
	delete(s.bus.subs, s.id)
	s.bus.mu.Unlock()
	s.closeChan()
}

func (s *Subscription[E]) closeChan() { s.once.Do(func() { close(s.c) }) }

// Subscribe registers a subscriber with a channel of the given capacity.
func (b *Bus[E]) Subscribe(buffer int, filter Filter[E]) (*Subscription[E], error) {
	if buffer <= 0 {
		return nil, ErrBadBuffer
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	b.nextID++
	s := &Subscription[E]{c: make(chan E, buffer), id: b.nextID, bus: b, filter: filter}
	b.subs[s.id] = s
	return s, nil
}

// Publish delivers e to every matching subscriber without blocking and
// returns how many received it. Publishing on a closed bus is a no-op.
func (b *Bus[E]) Publish(e E) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return 0
	}
	b.published.Add(1)
	delivered := 0
	for _, s := range b.subs {
		if s.filter != nil && !s.filter(e) {
			continue
		}
		select {
		case s.c <- e:
			delivered++
		default:
			s.missed.Add(1)
			b.missed.Add(1)
		}
	}
	return delivered
}

// Close closes every subscription. Later publishes are dropped.
func (b *Bus[E]) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, s := range b.subs {
		s.closeChan()
		delete(b.subs, id)
	}
}

// Drain calls fn with each event from c until c closes or done closes.
// Consumers run it on their own goroutine.
func Drain[E any](c <-chan E, done <-chan struct{}, fn func(E)) {
	for {
		select {
		case e, ok := <-c:
			if !ok {
				return
			}
			fn(e)
		case <-done:
			return
		}
	}
}

// Stats is a point-in-time view of the bus.
type Stats struct {
	Subscribers int
	Published   uint64
	Missed      uint64
}

// Stats reports subscriber count and lifetime totals.
func (b *Bus[E]) Stats() Stats {
	b.mu.RLock()
	n := len(b.subs)
	b.mu.RUnlock()
	return Stats{Subscribers: n, Published: b.published.Load(), Missed: b.missed.Load()}
}
