// Package session runs one conversation. A session holds no state of its
// own beyond its immutable config: the transcript lives in the store and
// is read back when needed, so a session can be closed, resumed or
// rewound at any point without loss. Every goroutine a session starts is
// tracked and stopped by Close.
package session

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/meter"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// ErrClosed is returned by a closed session.
var ErrClosed = errors.New("session: closed")

// Publisher receives session events.
type Publisher interface {
	Publish(e domain.Event) int
}

// Deps are the collaborators every session shares.
type Deps struct {
	Store  ports.SessionStore
	Meter  *meter.Meter
	Events Publisher
	Clock  ports.Clock
	IDs    ports.IDSource
}

// Session is one live conversation.
type Session struct {
	id   domain.SessionID
	cfg  config.Config
	deps Deps

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.RWMutex
	closed bool
}

// Start creates a new session for model.
func Start(ctx context.Context, cfg config.Config, deps Deps, model domain.ModelID) (*Session, error) {
	id := domain.NewID[domain.SessionID](deps.IDs.NewID())
	now := deps.Clock.Now()
	if err := deps.Store.Create(ctx, ports.SessionMeta{ID: id, Model: model, Created: now, Updated: now}); err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	return bind(ctx, cfg, deps, id), nil
}

// Resume reopens a stored session.
func Resume(ctx context.Context, cfg config.Config, deps Deps, id domain.SessionID) (*Session, error) {
	if _, _, err := deps.Store.Load(ctx, id); err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	return bind(ctx, cfg, deps, id), nil
}

func bind(ctx context.Context, cfg config.Config, deps Deps, id domain.SessionID) *Session {
	c, cancel := context.WithCancel(ctx)
	return &Session{id: id, cfg: cfg, deps: deps, ctx: c, cancel: cancel}
}

// ID identifies the session.
func (s *Session) ID() domain.SessionID { return s.id }

// Config is the session's immutable configuration.
func (s *Session) Config() config.Config { return s.cfg }

// Context ends when the session closes.
func (s *Session) Context() context.Context { return s.ctx }

// Go runs fn on a goroutine owned by the session. fn must return once
// its context ends; Close waits for it.
func (s *Session) Go(fn func(ctx context.Context)) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	s.wg.Go(func() { fn(s.ctx) })
	return nil
}

// Append persists messages. Assistant messages' usage is metered and
// published, priced at model's rates.
func (s *Session) Append(ctx context.Context, agent domain.AgentID, model domain.Model, msgs ...domain.Message) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if err := s.deps.Store.Append(ctx, s.id, msgs...); err != nil {
		return fmt.Errorf("session: %w", err)
	}
	for _, m := range msgs {
		s.spend(agent, model, m.Usage)
	}
	return nil
}

// Spend meters usage that no stored message carries, such as a side
// question's, priced at model's rates.
func (s *Session) Spend(agent domain.AgentID, model domain.Model, u domain.Usage) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.closed {
		s.spend(agent, model, u)
	}
}

func (s *Session) spend(agent domain.AgentID, model domain.Model, u domain.Usage) {
	if u.Total() == 0 {
		return
	}
	cost := model.Cost(u)
	s.deps.Meter.Record(agent, u, cost)
	s.deps.Events.Publish(domain.UsageRecorded{
		Meta:  domain.Meta{At: s.deps.Clock.Now(), Session: s.id, Agent: agent},
		Usage: u, Cost: cost,
	})
}

// Transcript reads the full transcript back from the store.
func (s *Session) Transcript(ctx context.Context) (ports.SessionMeta, []domain.Message, error) {
	return s.deps.Store.Load(ctx, s.id)
}

// Update changes the session's stored settings: name, model, effort.
func (s *Session) Update(ctx context.Context, patch ports.MetaPatch) error {
	return s.deps.Store.Update(ctx, s.id, patch)
}

// Close cancels the session's context and waits for its goroutines.
// It is safe to call more than once.
func (s *Session) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
}
