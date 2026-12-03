// Package control is the main agent's session controller: it owns the
// settings the user changes from the shell (model, effort), persists
// them with the session, and runs turns with the current settings while
// holding a model slot from the governor.
package control

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// ErrUnknownModel is returned for a model that is not in the catalogue.
var ErrUnknownModel = errors.New("unknown model")

// Slots is the slice of the governor a turn needs.
type Slots interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
}

// Store persists the session's settings.
type Store interface {
	Update(ctx context.Context, patch ports.MetaPatch) error
}

// Sender runs one conversation turn.
type Sender interface {
	Send(ctx context.Context, s chat.Settings, text string) iter.Seq2[domain.Chunk, error]
	Mark(ctx context.Context, s chat.Settings, mark domain.Mark, summary string) error
	Footprint(ctx context.Context, s chat.Settings) (domain.Footprint, error)
}

// Controller holds one session's settings.
type Controller struct {
	conv   Sender
	slots  Slots
	store  Store
	models []domain.Model

	mu        sync.Mutex
	settings  chat.Settings
	name      string
	lastInput int64
}

// New returns a controller starting from settings.
func New(conv Sender, slots Slots, store Store, models []domain.Model, settings chat.Settings) *Controller {
	return &Controller{conv: conv, slots: slots, store: store, models: models, settings: settings}
}

// Models returns the catalogue.
func (c *Controller) Models() []domain.Model { return c.models }

// Settings returns the current settings.
func (c *Controller) Settings() chat.Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// Name returns the session's display name.
func (c *Controller) Name() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.name
}

// Rename sets the session's display name and stores it.
func (c *Controller) Rename(ctx context.Context, name string) error {
	if err := c.store.Update(ctx, ports.MetaPatch{Name: &name}); err != nil {
		return err
	}
	c.mu.Lock()
	c.name = name
	c.mu.Unlock()
	return nil
}

// Effort returns the current reasoning effort.
func (c *Controller) Effort() domain.Effort { return c.Settings().Effort }

// Model returns the current model.
func (c *Controller) Model() domain.Model { return c.Settings().Model }

// SetModel switches the model for the next turns and stores the choice.
func (c *Controller) SetModel(ctx context.Context, id domain.ModelID) (domain.Model, error) {
	i := slices.IndexFunc(c.models, func(m domain.Model) bool { return m.ID == id })
	if i < 0 {
		return domain.Model{}, fmt.Errorf("%w: %s", ErrUnknownModel, id)
	}
	if err := c.store.Update(ctx, ports.MetaPatch{Model: &id}); err != nil {
		return domain.Model{}, err
	}
	c.mu.Lock()
	c.settings.Model = c.models[i]
	c.lastInput = 0
	c.mu.Unlock()
	return c.models[i], nil
}

// SetEffort changes reasoning effort for the next turns and stores it.
func (c *Controller) SetEffort(ctx context.Context, e domain.Effort) error {
	if err := c.store.Update(ctx, ports.MetaPatch{Effort: &e}); err != nil {
		return err
	}
	c.mu.Lock()
	c.settings.Effort = e
	c.mu.Unlock()
	return nil
}

// Clear starts a fresh context: later turns see nothing said before. The
// transcript keeps everything, so /resume and /rewind still can.
func (c *Controller) Clear(ctx context.Context) error {
	if err := c.conv.Mark(ctx, c.Settings(), domain.MarkClear, ""); err != nil {
		return err
	}
	c.mu.Lock()
	c.lastInput = 0
	c.mu.Unlock()
	return nil
}

// Footprint estimates the context the next turn would start with.
func (c *Controller) Footprint(ctx context.Context) (domain.Footprint, error) {
	return c.conv.Footprint(ctx, c.Settings())
}

// ContextUsed is the fraction of the model's context window the last
// request filled.
func (c *Controller) ContextUsed() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return float64(c.lastInput) / float64(max(1, c.settings.Model.ContextTokens))
}

// Send runs a turn with the settings current when it starts.
func (c *Controller) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		release, err := c.slots.Acquire(ctx, governor.ClassModel, 1)
		if err != nil {
			yield(nil, err)
			return
		}
		defer release()
		for ch, err := range c.conv.Send(ctx, c.Settings(), text) {
			if u, ok := ch.(domain.UsageChunk); ok && u.Usage.InputTokens > 0 {
				c.mu.Lock()
				c.lastInput = u.Usage.InputTokens
				c.mu.Unlock()
			}
			if !yield(ch, err) {
				return
			}
		}
	}
}
