package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// ErrClosed means the connection to obscura is gone.
var ErrClosed = errors.New("cdp: connection closed")

// Error is an error answer from the browser.
type Error struct {
	Method  string
	Code    int64  `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("cdp: %s: %s (%d)", e.Method, e.Message, e.Code) }

// Event is one CDP event. Session is empty for browser-level events.
type Event struct {
	Session string
	Method  string
	Params  json.RawMessage
}

// message is any CDP message on the wire.
type message struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    any             `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// incoming is a decoded message from the browser.
type incoming struct {
	ID        int64           `json:"id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	SessionID string          `json:"sessionId"`
	Result    json.RawMessage `json:"result"`
	Error     *Error          `json:"error"`
}

// Conn is one CDP connection: calls match answers by id, events go to
// one handler. Tabs share it as flattened sessions.
type Conn struct {
	ws      *ws
	onEvent func(Event)

	mu      sync.Mutex
	next    int64
	pending map[int64]chan incoming
	err     error

	done chan struct{}
}

// Dial connects to a CDP WebSocket URL on loopback. onEvent runs on the
// reader goroutine and must not block.
func Dial(ctx context.Context, url, token string, maxMessage int64, onEvent func(Event)) (*Conn, error) {
	w, err := dialWS(ctx, url, token, maxMessage)
	if err != nil {
		return nil, err
	}
	c := &Conn{ws: w, onEvent: onEvent, pending: map[int64]chan incoming{}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

// read routes messages until the socket ends. It is the only goroutine
// a connection owns.
func (c *Conn) read() {
	defer close(c.done)
	for {
		raw, err := c.ws.Read()
		if err != nil {
			c.fail(err)
			return
		}
		var m incoming
		if err := json.Unmarshal(raw, &m); err != nil {
			continue // a malformed message is dropped, not fatal
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		if m.Method != "" && c.onEvent != nil {
			c.onEvent(Event{Session: m.SessionID, Method: m.Method, Params: m.Params})
		}
	}
}

// fail ends every pending call.
func (c *Conn) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = fmt.Errorf("%w: %v", ErrClosed, err) //nolint:errorlint // the cause is detail
	}
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

// Alive reports whether the connection still reads.
func (c *Conn) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Call sends method with params on session ("" for the browser) and
// decodes the answer into result, which may be nil.
func (c *Conn) Call(ctx context.Context, session, method string, params, result any) error {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.next++
	id := c.next
	ch := make(chan incoming, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	raw, err := json.Marshal(message{ID: id, Method: method, Params: params, SessionID: session})
	if err == nil {
		err = c.ws.Send(raw)
	}
	if err != nil {
		c.forget(id)
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.err
		}
		if m.Error != nil {
			m.Error.Method = method
			return m.Error
		}
		if result == nil || len(m.Result) == 0 {
			return nil
		}
		return json.Unmarshal(m.Result, result)
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	}
}

func (c *Conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Close drops the connection and waits for its reader.
func (c *Conn) Close() error {
	err := c.ws.Close()
	<-c.done
	return err
}
