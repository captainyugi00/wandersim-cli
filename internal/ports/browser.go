package ports

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// ErrNoTab is returned for a tab the browser does not have.
var ErrNoTab = errors.New("browser: no such tab")

// Tab is one open page.
type Tab struct {
	ID    domain.TabID `json:"id"`
	URL   string       `json:"url"`
	Title string       `json:"title"`
}

// ConsoleEntry is one console message a page logged.
type ConsoleEntry struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// NetworkEntry is one request a page made.
type NetworkEntry struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	// Status is 0 until the response arrives.
	Status int    `json:"status,omitempty"`
	Type   string `json:"type,omitempty"`
	// Failed is set when the request failed, with the reason.
	Failed string `json:"failed,omitempty"`
}

// Point is a position in CSS pixels from the viewport's top left.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Browser drives web pages. Its only implementation talks CDP to the
// shared obscura process (docs/adr/0005); tests use a fake.
type Browser interface {
	// Tabs lists the open tabs, oldest first.
	Tabs(ctx context.Context) ([]Tab, error)
	// NewTab opens a tab, at url unless it is empty.
	NewTab(ctx context.Context, url string) (Tab, error)
	CloseTab(ctx context.Context, id domain.TabID) error
	// Navigate loads url in the tab and returns it once the document is
	// ready.
	Navigate(ctx context.Context, id domain.TabID, url string) (Tab, error)
	// Evaluate runs a JavaScript expression, awaiting a promise, and
	// returns its value as JSON.
	Evaluate(ctx context.Context, id domain.TabID, expr string) (json.RawMessage, error)
	// Screenshot captures the viewport as PNG.
	Screenshot(ctx context.Context, id domain.TabID) ([]byte, error)
	// Click presses and releases the left button at p.
	Click(ctx context.Context, id domain.TabID, p Point) error
	// Type sends text as key presses to the focused element.
	Type(ctx context.Context, id domain.TabID, text string) error
	// Key presses one key, by its DOM key name (Enter, Tab, ArrowDown).
	Key(ctx context.Context, id domain.TabID, key string) error
	// Scroll turns the wheel by delta at p.
	Scroll(ctx context.Context, id domain.TabID, p, delta Point) error
	// Console returns the tab's recent console messages, oldest first.
	Console(ctx context.Context, id domain.TabID) ([]ConsoleEntry, error)
	// Network returns the tab's recent requests, oldest first.
	Network(ctx context.Context, id domain.TabID) ([]NetworkEntry, error)
	Close() error
}
