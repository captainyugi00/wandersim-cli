// Package mailbox gives every running agent a bounded mailbox. Peers
// (send_message) and the user post letters into it; the agent's
// conversation takes them at its next turn boundary and records them in
// its transcript. A box holds at most Capacity letters of at most
// MaxLetter bytes each, so memory is bounded per agent; a full box
// refuses new letters rather than growing or dropping old ones. Boxes
// start no goroutines and allocate nothing until a letter arrives, so
// thousands of agents cost a map entry each. A box is freed when its
// agent closes it; letters still in it are dropped.
package mailbox

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Errors.
var (
	// ErrNoMailbox is returned when posting to an agent that has no open
	// box: it never existed or has ended.
	ErrNoMailbox = errors.New("mailbox: no such agent")
	// ErrFull is returned when the recipient's box holds Capacity
	// letters it has not taken yet.
	ErrFull = errors.New("mailbox: full")
	// ErrTooLong is returned for a letter over MaxLetter bytes.
	ErrTooLong = errors.New("mailbox: letter too long")
	// ErrEmpty is returned for a blank letter.
	ErrEmpty = errors.New("mailbox: empty letter")
	// ErrOpen is returned when opening a box an agent already has.
	ErrOpen = errors.New("mailbox: already open")
)

// Options bound the mailboxes.
type Options struct {
	// Capacity is the most letters one box holds untaken.
	Capacity int
	// MaxLetter caps one letter's text, in bytes.
	MaxLetter int
	Clock     ports.Clock
}

// OptionsFrom builds options from the mailbox config section.
func OptionsFrom(c config.Mailbox, clock ports.Clock) Options {
	return Options{Capacity: c.Capacity, MaxLetter: int(c.MaxLetter), Clock: clock}
}

// Mailboxes is every open box, by agent.
type Mailboxes struct {
	o     Options
	mu    sync.RWMutex
	boxes map[domain.AgentID]*Box
}

// New returns an empty set of mailboxes.
func New(o Options) *Mailboxes {
	o.Capacity = max(1, o.Capacity)
	return &Mailboxes{o: o, boxes: map[domain.AgentID]*Box{}}
}

// Open gives agent a box. It fails with ErrOpen if agent already has
// one. Close the box when the agent ends.
func (m *Mailboxes) Open(agent domain.AgentID) (*Box, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.boxes[agent]; ok {
		return nil, fmt.Errorf("%w: %s", ErrOpen, agent)
	}
	b := &Box{m: m, agent: agent}
	m.boxes[agent] = b
	return b, nil
}

// Post puts a letter from from into to's box.
func (m *Mailboxes) Post(from, to domain.AgentID, text string) error {
	if strings.TrimSpace(text) == "" {
		return ErrEmpty
	}
	if m.o.MaxLetter > 0 && len(text) > m.o.MaxLetter {
		return fmt.Errorf("%w: %d bytes, at most %d", ErrTooLong, len(text), m.o.MaxLetter)
	}
	m.mu.RLock()
	b := m.boxes[to]
	m.mu.RUnlock()
	if b == nil {
		return fmt.Errorf("%w: %s", ErrNoMailbox, to)
	}
	return b.put(domain.Letter{From: from, Text: text, At: m.o.Clock.Now()})
}

// Has reports whether agent has an open box.
func (m *Mailboxes) Has(agent domain.AgentID) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.boxes[agent]
	return ok
}

// Len counts open boxes.
func (m *Mailboxes) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.boxes)
}

// Box is one agent's mailbox.
type Box struct {
	m     *Mailboxes
	agent domain.AgentID

	mu      sync.Mutex
	letters []domain.Letter
	closed  bool
}

func (b *Box) put(l domain.Letter) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.closed:
		return fmt.Errorf("%w: %s", ErrNoMailbox, b.agent)
	case len(b.letters) >= b.m.o.Capacity:
		return fmt.Errorf("%w: %s has %d letters waiting", ErrFull, b.agent, len(b.letters))
	}
	b.letters = append(b.letters, l)
	return nil
}

// Take empties the box and returns its letters, oldest first, or nil
// when there are none.
func (b *Box) Take() []domain.Letter {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.letters
	b.letters = nil
	return out
}

// Pending counts letters waiting.
func (b *Box) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.letters)
}

// Close frees the box and drops its letters; posting to the agent fails
// from now on. It returns how many letters were dropped and is safe to
// call more than once.
func (b *Box) Close() int {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0
	}
	b.closed = true
	dropped := len(b.letters)
	b.letters = nil
	b.mu.Unlock()
	b.m.mu.Lock()
	if b.m.boxes[b.agent] == b {
		delete(b.m.boxes, b.agent)
	}
	b.m.mu.Unlock()
	return dropped
}
