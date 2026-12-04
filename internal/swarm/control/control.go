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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// ErrUnknownModel is returned for a model that is not in the catalogue.
var ErrUnknownModel = errors.New("unknown model")

// ErrEmptySummary is returned when the model's summary has no text; the
// context is left as it was.
var ErrEmptySummary = errors.New("the model returned an empty summary")

// ErrBusy is returned when a session cannot change while a turn runs.
var ErrBusy = errors.New("a turn is running; wait for it or press esc")

// Binding is the session a controller drives: its conversation, its
// settings store, and how to close it.
type Binding struct {
	ID    domain.SessionID
	Conv  Sender
	Store Store
	Close func()
}

// Opener reopens a stored session, returning it bound, its settings and
// its transcript.
type Opener func(ctx context.Context, id domain.SessionID) (Binding, ports.SessionMeta, []domain.Message, error)

// Options are a controller's fixed policies.
type Options struct {
	// AutoCompactAt is the context fill, as a fraction of the window,
	// after which a turn ends by compacting. Zero turns it off.
	AutoCompactAt float64
	// CompactPrompt asks the model for the summary.
	CompactPrompt string
	// BtwPrompt frames a side question.
	BtwPrompt string
	// Open reopens stored sessions, for Resume.
	Open Opener
	// Restore puts back every file the session changed at or after a
	// time, for Rewind, and returns their paths.
	Restore func(ctx context.Context, since time.Time) ([]string, error)
	// Prompt returns the system prompt the user chose for a model; empty
	// means none. Nil keeps the starting settings' prompt.
	Prompt func(model domain.ModelID) string
}

// ErrNoTurn is returned when a rewind names no prompt in the context.
var ErrNoTurn = errors.New("no such prompt in the current context")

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
	Wake(ctx context.Context, s chat.Settings) iter.Seq2[domain.Chunk, error]
	Mark(ctx context.Context, s chat.Settings, mark domain.Mark, summary string) error
	Aside(ctx context.Context, s chat.Settings, instruction string) iter.Seq2[domain.Chunk, error]
	Transcript(ctx context.Context) ([]domain.Message, error)
	Rewind(ctx context.Context, s chat.Settings, to domain.MessageID) error
	Footprint(ctx context.Context, s chat.Settings) (domain.Footprint, error)
	Spend(s chat.Settings, u domain.Usage)
}

// Controller holds one session's settings.
type Controller struct {
	slots  Slots
	models []domain.Model
	opts   Options
	// busy counts running turns and compactions; Resume waits for none.
	busy atomic.Int32

	mu        sync.Mutex
	binding   Binding
	settings  chat.Settings
	name      string
	lastInput int64
}

// New returns a controller driving b, starting from settings.
func New(b Binding, slots Slots, models []domain.Model, settings chat.Settings, opts Options) *Controller {
	return &Controller{binding: b, slots: slots, models: models, settings: settings, opts: opts}
}

// bound returns the session the controller drives now.
func (c *Controller) bound() Binding {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.binding
}

// ID returns the current session's ID.
func (c *Controller) ID() domain.SessionID { return c.bound().ID }

// Close closes the current session.
func (c *Controller) Close() {
	if b := c.bound(); b.Close != nil {
		b.Close()
	}
}

// Resume switches to a stored session: its model, effort and name become
// current, and the old session closes. It returns the transcript.
func (c *Controller) Resume(ctx context.Context, id domain.SessionID) ([]domain.Message, error) {
	if c.busy.Load() > 0 {
		return nil, ErrBusy
	}
	b, meta, msgs, err := c.opts.Open(ctx, id)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	old := c.binding
	c.binding, c.name, c.lastInput = b, meta.Name, 0
	if i := slices.IndexFunc(c.models, func(m domain.Model) bool { return m.ID == meta.Model }); i >= 0 {
		c.settings.Model = c.models[i]
	}
	if meta.Effort != nil {
		c.settings.Effort = *meta.Effort
	}
	c.settings.Goal = meta.Goal
	c.mu.Unlock()
	if old.Close != nil {
		old.Close()
	}
	if f, err := b.Conv.Footprint(ctx, c.Settings()); err == nil {
		c.mu.Lock()
		c.lastInput = f.Total()
		c.mu.Unlock()
	}
	return msgs, nil
}

// Models returns the catalogue.
func (c *Controller) Models() []domain.Model { return c.models }

// Settings returns the current settings. The user's prompt is the one
// the current model runs with now, so it follows /model, /resume and
// changes to the prompt library.
func (c *Controller) Settings() chat.Settings {
	c.mu.Lock()
	s := c.settings
	c.mu.Unlock()
	if c.opts.Prompt != nil {
		s.Prompt = c.opts.Prompt(s.Model.ID)
	}
	return s
}

// Name returns the session's display name.
func (c *Controller) Name() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.name
}

// Rename sets the session's display name and stores it.
func (c *Controller) Rename(ctx context.Context, name string) error {
	if err := c.bound().Store.Update(ctx, ports.MetaPatch{Name: &name}); err != nil {
		return err
	}
	c.mu.Lock()
	c.name = name
	c.mu.Unlock()
	return nil
}

// Goal returns the session's goal; empty means none.
func (c *Controller) Goal() string { return c.Settings().Goal }

// SetGoal sets the session's goal, kept in every request's system
// prompt from the next one on, and stores it. Empty clears it.
func (c *Controller) SetGoal(ctx context.Context, goal string) error {
	if err := c.bound().Store.Update(ctx, ports.MetaPatch{Goal: &goal}); err != nil {
		return err
	}
	c.mu.Lock()
	c.settings.Goal = goal
	c.mu.Unlock()
	return nil
}

// SetSystem sets the system prompt later turns start with, such as the
// runtime manual. It is not stored with the session.
func (c *Controller) SetSystem(system string) {
	c.mu.Lock()
	c.settings.System = system
	c.mu.Unlock()
}

// Spend meters usage that belongs to the session's turns but no stored
// message carries, such as a swarm's planning call: priced at the
// current model and charged to the session's agent.
func (c *Controller) Spend(u domain.Usage) { c.bound().Conv.Spend(c.Settings(), u) }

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
	if err := c.bound().Store.Update(ctx, ports.MetaPatch{Model: &id}); err != nil {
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
	if err := c.bound().Store.Update(ctx, ports.MetaPatch{Effort: &e}); err != nil {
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
	if err := c.bound().Conv.Mark(ctx, c.Settings(), domain.MarkClear, ""); err != nil {
		return err
	}
	c.mu.Lock()
	c.lastInput = 0
	c.mu.Unlock()
	return nil
}

// Footprint estimates the context the next turn would start with.
func (c *Controller) Footprint(ctx context.Context) (domain.Footprint, error) {
	return c.bound().Conv.Footprint(ctx, c.Settings())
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
	return c.turn(ctx, func(s chat.Settings) iter.Seq2[domain.Chunk, error] { return c.bound().Conv.Send(ctx, s, text) })
}

// Wake runs a turn on the letters waiting for the agent, such as a
// finished run's report, with no message from the user.
func (c *Controller) Wake(ctx context.Context) iter.Seq2[domain.Chunk, error] {
	return c.turn(ctx, func(s chat.Settings) iter.Seq2[domain.Chunk, error] { return c.bound().Conv.Wake(ctx, s) })
}

// turn runs one of the conversation's turns under a model slot,
// following its context use and compacting after it when that is due.
func (c *Controller) turn(ctx context.Context, run func(chat.Settings) iter.Seq2[domain.Chunk, error]) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		c.busy.Add(1)
		defer c.busy.Add(-1)
		release, err := c.slots.Acquire(ctx, governor.ClassModel, 1)
		if err != nil {
			yield(nil, err)
			return
		}
		defer release()
		for ch, err := range run(c.Settings()) {
			if u, ok := ch.(domain.UsageChunk); ok && u.Usage.InputTokens > 0 {
				c.mu.Lock()
				c.lastInput = u.Usage.InputTokens
				c.mu.Unlock()
			}
			if !yield(ch, err) || err != nil {
				return
			}
		}
		if c.opts.AutoCompactAt > 0 && c.ContextUsed() >= c.opts.AutoCompactAt {
			c.compact(ctx, "", true, yield)
		}
	}
}

// Compact replaces the context with the model's summary of it, streaming
// the summary as it is written. focus, if any, says what to keep.
func (c *Controller) Compact(ctx context.Context, focus string) iter.Seq2[domain.Chunk, error] {
	return c.holding(ctx, func(ctx context.Context, yield func(domain.Chunk, error) bool) {
		c.compact(ctx, focus, false, yield)
	})
}

// Btw streams the answer to a side question asked over the current
// context. Neither the question nor the answer is stored, so later turns
// never see them; the call's tokens are metered.
func (c *Controller) Btw(ctx context.Context, question string) iter.Seq2[domain.Chunk, error] {
	return c.holding(ctx, func(ctx context.Context, yield func(domain.Chunk, error) bool) {
		for ch, err := range c.bound().Conv.Aside(ctx, c.Settings(), c.opts.BtwPrompt+"\n\n"+question) {
			if !yield(ch, err) || err != nil {
				return
			}
		}
	})
}

// holding runs fn as a stream while the controller counts as busy and
// holds a model slot.
func (c *Controller) holding(ctx context.Context, fn func(ctx context.Context, yield func(domain.Chunk, error) bool)) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		c.busy.Add(1)
		defer c.busy.Add(-1)
		release, err := c.slots.Acquire(ctx, governor.ClassModel, 1)
		if err != nil {
			yield(nil, err)
			return
		}
		defer release()
		fn(ctx, yield)
	}
}

// compact runs one compaction while the caller holds a model slot.
func (c *Controller) compact(ctx context.Context, focus string, auto bool, yield func(domain.Chunk, error) bool) {
	s, conv := c.Settings(), c.bound().Conv
	before, err := conv.Footprint(ctx, s)
	if err != nil {
		yield(nil, err)
		return
	}
	instruction := c.opts.CompactPrompt
	if focus != "" {
		instruction += "\n\n" + focus
	}
	var summary strings.Builder
	for ch, err := range conv.Aside(ctx, s, instruction) {
		if d, ok := ch.(domain.TextDelta); ok {
			summary.WriteString(d.Text)
		}
		if !yield(ch, err) || err != nil {
			return
		}
	}
	text := strings.TrimSpace(summary.String())
	if text == "" {
		yield(nil, ErrEmptySummary)
		return
	}
	if err := conv.Mark(ctx, s, domain.MarkCompact, text); err != nil {
		yield(nil, err)
		return
	}
	after, err := conv.Footprint(ctx, s)
	if err != nil {
		yield(nil, err)
		return
	}
	c.mu.Lock()
	c.lastInput = after.Total()
	c.mu.Unlock()
	yield(domain.Compacted{Before: before.Total(), After: after.Total(), Auto: auto}, nil)
}

// Turns returns the prompts in the current context, oldest first: the
// points Rewind can return to.
func (c *Controller) Turns(ctx context.Context) ([]domain.Message, error) {
	msgs, err := c.bound().Conv.Transcript(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(domain.Context(msgs), func(m domain.Message) bool { return m.Role != domain.RoleUser }), nil
}

// Rewind returns to just before the prompt to: files the session changed
// since then are restored, then the conversation drops that prompt and
// everything after it. It returns the context as it now is and the
// restored files.
func (c *Controller) Rewind(ctx context.Context, to domain.MessageID) ([]domain.Message, []string, error) {
	if c.busy.Load() > 0 {
		return nil, nil, ErrBusy
	}
	turns, err := c.Turns(ctx)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(turns, func(m domain.Message) bool { return m.ID == to })
	if i < 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoTurn, to)
	}
	var files []string
	if c.opts.Restore != nil {
		if files, err = c.opts.Restore(ctx, turns[i].At); err != nil {
			return nil, nil, err
		}
	}
	s, conv := c.Settings(), c.bound().Conv
	if err := conv.Rewind(ctx, s, to); err != nil {
		return nil, files, err
	}
	msgs, err := conv.Transcript(ctx)
	if err != nil {
		return nil, files, err
	}
	if f, err := conv.Footprint(ctx, s); err == nil {
		c.mu.Lock()
		c.lastInput = f.Total()
		c.mu.Unlock()
	}
	return domain.Context(msgs), files, nil
}
