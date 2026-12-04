// Package ports declares the interfaces the core needs from the outside
// world. Adapters implement them; only internal/app picks which
// implementation runs (docs/adr/0001).
package ports

import (
	"context"
	"io"
	"iter"
	"net/http"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Provider is a model backend: the wandersim OpenAI-compatible API, or
// the scripted mock when api.provider is mock.
type Provider interface {
	// Models lists the catalogue.
	Models(ctx context.Context) ([]domain.Model, error)
	// Stream runs one model call. The sequence ends after a DoneChunk or
	// the first error. Breaking out of the loop cancels the call.
	Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error]
}

// HTTPRequest is a transport-neutral HTTP request.
type HTTPRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

// HTTPResponse is a transport-neutral HTTP response. The caller must
// close Body; it streams, so tokens arrive as they are sent.
type HTTPResponse struct {
	Status int
	Header http.Header
	Body   io.ReadCloser
}

// Transport performs HTTP requests. Every network call in the CLI goes
// through it, and its only implementation is the wreq sidecar
// (docs/adr/0002).
type Transport interface {
	Do(ctx context.Context, req HTTPRequest) (*HTTPResponse, error)
	Close() error
}

// SessionMeta describes a stored session.
type SessionMeta struct {
	ID    domain.SessionID `json:"id"`
	Name  string           `json:"name"`
	Model domain.ModelID   `json:"model"`
	// Effort is the session's reasoning effort; nil means the configured
	// default.
	Effort   *domain.Effort `json:"effort,omitempty"`
	Created  time.Time      `json:"created"`
	Updated  time.Time      `json:"updated"`
	Messages int            `json:"messages"`
	Preview  string         `json:"preview"`
	// Goal is what the user set with /goal; empty means none.
	Goal string `json:"goal,omitempty"`
}

// SessionStore persists transcripts. Sessions are append-only logs; the
// runtime keeps no other state (stateless sessions).
type SessionStore interface {
	Create(ctx context.Context, meta SessionMeta) error
	Append(ctx context.Context, id domain.SessionID, msgs ...domain.Message) error
	Load(ctx context.Context, id domain.SessionID) (SessionMeta, []domain.Message, error)
	List(ctx context.Context) ([]SessionMeta, error)
	Update(ctx context.Context, id domain.SessionID, patch MetaPatch) error
}

// MetaPatch changes a session's settings; nil fields stay as they are.
type MetaPatch struct {
	Name   *string
	Model  *domain.ModelID
	Effort *domain.Effort
	Goal   *string
}

// Apply returns meta with the patch applied.
func (p MetaPatch) Apply(meta SessionMeta) SessionMeta {
	if p.Name != nil {
		meta.Name = *p.Name
	}
	if p.Model != nil {
		meta.Model = *p.Model
	}
	if p.Effort != nil {
		e := *p.Effort
		meta.Effort = &e
	}
	if p.Goal != nil {
		meta.Goal = *p.Goal
	}
	return meta
}

// Clock tells the time. Tests use a fixed or stepped clock.
type Clock interface {
	Now() time.Time
}

// PromptLibrary stores the user's system prompts, one file each, in a
// user directory and a project directory. A project prompt hides a user
// prompt of the same name.
type PromptLibrary interface {
	// List returns the visible prompts, sorted by name.
	List(ctx context.Context) ([]domain.Prompt, error)
	// Save writes p in its scope, creating or replacing it, and returns it
	// as stored, with its path.
	Save(ctx context.Context, p domain.Prompt) (domain.Prompt, error)
	// Delete removes the prompt name from scope.
	Delete(ctx context.Context, name domain.PromptName, scope domain.PromptScope) error
}

// IDSource mints unique identifiers.
type IDSource interface {
	NewID() string
}
