// Package sysprompt decides which system prompt each model runs with.
// A Book keeps the user's prompt library in memory, the assignment of
// prompts to models and the default prompt, and saves every change to
// the settings file. The prompt text is the user's; the CLI adds only its
// runtime manual (see chat.Conversation).
package sysprompt

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Settings keys a Book writes.
const (
	assignKey    = "prompts.assign"
	defaultKey   = "prompts.default"
	dismissedKey = "prompts.dismissed"
)

// Errors.
var (
	ErrUnknown = errors.New("no such prompt")
	ErrExists  = errors.New("a prompt with that name exists")
	ErrBadName = errors.New("a prompt name is letters, digits, dashes, underscores and dots")
)

// Saver stores one settings key, as config.File.Patch does.
type Saver interface {
	Patch(key string, value any) error
}

// Book is the prompt library with its assignments. It is safe for
// concurrent use: turns read it while commands change it.
type Book struct {
	lib  ports.PromptLibrary
	save Saver

	mu      sync.RWMutex
	prompts []domain.Prompt
	assign  map[domain.ModelID]domain.PromptName
	def     domain.PromptName
	// dismissed are models whose warning the user turned off.
	dismissed []domain.ModelID
}

// New returns a book over lib, starting from the configured assignments.
// Call Reload to read the library.
func New(lib ports.PromptLibrary, save Saver, cfg config.Prompts) *Book {
	assign := maps.Clone(cfg.Assign)
	if assign == nil {
		assign = map[domain.ModelID]domain.PromptName{}
	}
	return &Book{lib: lib, save: save, assign: assign, def: cfg.Default, dismissed: slices.Clone(cfg.Dismissed)}
}

// Warn reports whether model runs without a system prompt and the user
// has not dismissed the warning for it.
func (b *Book) Warn(model domain.ModelID) bool {
	if _, ok := b.For(model); ok {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return !slices.Contains(b.dismissed, model)
}

// Dismiss turns off the missing-prompt warning for model and saves it.
func (b *Book) Dismiss(model domain.ModelID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if slices.Contains(b.dismissed, model) {
		return nil
	}
	next := append(slices.Clone(b.dismissed), model)
	if err := b.save.Patch(dismissedKey, next); err != nil {
		return err
	}
	b.dismissed = next
	return nil
}

// Reload rereads the library, picking up files edited outside the CLI.
func (b *Book) Reload(ctx context.Context) error {
	ps, err := b.lib.List(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.prompts = ps
	b.mu.Unlock()
	return nil
}

// Prompts returns the library, sorted by name.
func (b *Book) Prompts() []domain.Prompt {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return slices.Clone(b.prompts)
}

// Find returns the prompt called name.
func (b *Book) Find(name domain.PromptName) (domain.Prompt, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.find(name)
}

func (b *Book) find(name domain.PromptName) (domain.Prompt, bool) {
	i := slices.IndexFunc(b.prompts, func(p domain.Prompt) bool { return p.Name == name })
	if i < 0 {
		return domain.Prompt{}, false
	}
	return b.prompts[i], true
}

// For returns the prompt model runs with: its own, else the default.
// ok is false when neither is set or the named prompt is gone.
func (b *Book) For(model domain.ModelID) (domain.Prompt, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	name, ok := b.assign[model]
	if !ok {
		name = b.def
	}
	if name == "" {
		return domain.Prompt{}, false
	}
	return b.find(name)
}

// System returns the text of the prompt model runs with; empty means
// none.
func (b *Book) System(model domain.ModelID) string {
	p, _ := b.For(model)
	return p.Body
}

// Assigned returns the prompt assigned to model itself; empty means none.
func (b *Book) Assigned(model domain.ModelID) domain.PromptName {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.assign[model]
}

// Default returns the default prompt; empty means none.
func (b *Book) Default() domain.PromptName {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.def
}

// Assign gives model the prompt name, or takes its own prompt away when
// name is empty, and saves the assignments. A failed save changes
// nothing.
func (b *Book) Assign(model domain.ModelID, name domain.PromptName) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.known(name); err != nil {
		return err
	}
	next := maps.Clone(b.assign)
	if name == "" {
		delete(next, model)
	} else {
		next[model] = name
	}
	if err := b.save.Patch(assignKey, next); err != nil {
		return err
	}
	b.assign = next
	return nil
}

// SetDefault makes name the default prompt, or clears it when empty, and
// saves it.
func (b *Book) SetDefault(name domain.PromptName) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.known(name); err != nil {
		return err
	}
	if err := b.save.Patch(defaultKey, name); err != nil {
		return err
	}
	b.def = name
	return nil
}

// known checks that name is empty or in the library.
func (b *Book) known(name domain.PromptName) error {
	if _, ok := b.find(name); name != "" && !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, name)
	}
	return nil
}

// Create adds a user prompt called name with body and returns it.
func (b *Book) Create(ctx context.Context, name domain.PromptName, body string) (domain.Prompt, error) {
	if !name.Valid() {
		return domain.Prompt{}, ErrBadName
	}
	if _, ok := b.Find(name); ok {
		return domain.Prompt{}, fmt.Errorf("%w: %s", ErrExists, name)
	}
	p, err := b.lib.Save(ctx, domain.Prompt{Name: name, Body: body, Scope: domain.ScopeUser})
	if err != nil {
		return domain.Prompt{}, err
	}
	return p, b.Reload(ctx)
}

// Delete removes the prompt called name: the project's copy if there is
// one, else the user's. When no prompt of that name is left, models that
// used it lose it.
func (b *Book) Delete(ctx context.Context, name domain.PromptName) error {
	p, ok := b.Find(name)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, name)
	}
	if err := b.lib.Delete(ctx, name, p.Scope); err != nil {
		return err
	}
	if err := b.Reload(ctx); err != nil {
		return err
	}
	if _, still := b.Find(name); still {
		return nil
	}
	return b.forget(name)
}

// forget drops every reference to name.
func (b *Book) forget(name domain.PromptName) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := maps.Clone(b.assign)
	maps.DeleteFunc(next, func(_ domain.ModelID, n domain.PromptName) bool { return n == name })
	if len(next) != len(b.assign) {
		if err := b.save.Patch(assignKey, next); err != nil {
			return err
		}
		b.assign = next
	}
	if b.def == name {
		if err := b.save.Patch(defaultKey, domain.PromptName("")); err != nil {
			return err
		}
		b.def = ""
	}
	return nil
}
