package cdp

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// tab is one attached page. Its fields are guarded by Browser.tabsMu.
type tab struct {
	info    ports.Tab
	session string
	console *ring[ports.ConsoleEntry]
	network *ring[request]
	// requests finds a kept request by its CDP id.
	requests map[string]*ports.NetworkEntry
}

// request is a kept network entry and its CDP id.
type request struct {
	id    string
	entry *ports.NetworkEntry
}

func newTab(id domain.TabID, session string, o Options) *tab {
	return &tab{
		info: ports.Tab{ID: id}, session: session,
		console: newRing[ports.ConsoleEntry](o.ConsoleBuffer), network: newRing[request](o.NetworkBuffer),
		requests: map[string]*ports.NetworkEntry{},
	}
}

func (t *tab) snapshot(mu *sync.Mutex) ports.Tab {
	mu.Lock()
	defer mu.Unlock()
	return t.info
}

// onEvent records console and network events on their tab. It runs on
// the connection's reader and only takes the tab lock.
func (b *Browser) onEvent(ev Event) {
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	t := b.bySession[ev.Session]
	if ev.Method == evDetached {
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			t = b.bySession[p.SessionID]
		}
		if t != nil {
			b.removeLocked(t)
		}
		return
	}
	if t == nil {
		return
	}
	switch ev.Method {
	case evConsole:
		t.onConsole(ev.Params)
	case evException:
		t.onException(ev.Params)
	case evRequest:
		t.onRequest(ev.Params)
	case evResponse, evFailed:
		t.onResponse(ev.Params)
	}
}

func (t *tab) onConsole(raw json.RawMessage) {
	var p struct {
		Type string `json:"type"`
		Args []struct {
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"args"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	parts := make([]string, 0, len(p.Args))
	for _, a := range p.Args {
		var s string
		switch {
		case json.Unmarshal(a.Value, &s) == nil:
		case len(a.Value) > 0:
			s = string(a.Value)
		default:
			s = a.Description
		}
		parts = append(parts, s)
	}
	t.console.push(ports.ConsoleEntry{Level: p.Type, Text: strings.Join(parts, " ")})
}

func (t *tab) onException(raw json.RawMessage) {
	var p struct {
		Details struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	text := p.Details.Text
	if e := p.Details.Exception; e != nil && e.Description != "" {
		text = e.Description
	}
	t.console.push(ports.ConsoleEntry{Level: levelError, Text: text})
}

func (t *tab) onRequest(raw json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		Type      string `json:"type"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	e := &ports.NetworkEntry{Method: p.Request.Method, URL: p.Request.URL, Type: p.Type}
	if old, evicted := t.network.push(request{id: p.RequestID, entry: e}); evicted {
		delete(t.requests, old.id)
	}
	t.requests[p.RequestID] = e
}

func (t *tab) onResponse(raw json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		ErrorText string `json:"errorText"`
		Response  *struct {
			Status int `json:"status"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	e := t.requests[p.RequestID]
	if e == nil {
		return
	}
	if p.Response != nil {
		e.Status = p.Response.Status
	}
	if p.ErrorText != "" {
		e.Failed = p.ErrorText
	}
}

// ring keeps the newest n items.
type ring[T any] struct {
	buf   []T
	start int
	n     int
}

func newRing[T any](capacity int) *ring[T] { return &ring[T]{buf: make([]T, max(capacity, 1))} }

// push adds v, returning the item it evicted, if any.
func (r *ring[T]) push(v T) (T, bool) {
	var old T
	if r.n < len(r.buf) {
		r.buf[(r.start+r.n)%len(r.buf)] = v
		r.n++
		return old, false
	}
	old = r.buf[r.start]
	r.buf[r.start] = v
	r.start = (r.start + 1) % len(r.buf)
	return old, true
}

func (r *ring[T]) len() int { return r.n }

// items returns the kept items, oldest first.
func (r *ring[T]) items() []T {
	out := make([]T, r.n)
	for i := range r.n {
		out[i] = r.buf[(r.start+i)%len(r.buf)]
	}
	return out
}
