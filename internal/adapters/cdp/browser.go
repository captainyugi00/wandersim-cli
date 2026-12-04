// Package cdp implements ports.Browser over the Chrome DevTools Protocol,
// talking to the shared obscura process (docs/adr/0005). One WebSocket
// connection carries every tab as a flattened session; console messages
// and requests are kept per tab in bounded rings. The connection is
// opened on demand and reopened when obscura restarts.
package cdp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Endpoint is where a browser serves CDP.
type Endpoint struct {
	URL   string
	Token string
	// Generation changes whenever the browser process is replaced.
	Generation uint64
}

// Source hands out the endpoint of a running browser, starting one if
// needed; release ends the call that holds it.
type Source interface {
	Acquire(ctx context.Context) (ep Endpoint, release func(), err error)
}

// Handles counts open handles (the meter in production).
type Handles interface{ Handle() func() }

// Options configures the browser client.
type Options struct {
	// MaxMessage caps one CDP message; screenshots are the largest.
	MaxMessage int64
	// ConsoleBuffer and NetworkBuffer are how many entries a tab keeps.
	ConsoleBuffer int
	NetworkBuffer int
	Handles       Handles
}

// Browser is the CDP client.
type Browser struct {
	src  Source
	opts Options

	connMu sync.Mutex // held while (re)connecting; never during a call
	conn   *Conn
	gen    uint64
	handle func()

	tabsMu    sync.Mutex // guards the tab table; taken by the event reader
	tabs      map[domain.TabID]*tab
	bySession map[string]*tab
	order     []domain.TabID
}

var _ ports.Browser = (*Browser)(nil)

// New returns a client; nothing connects until the first call.
func New(src Source, opts Options) *Browser {
	return &Browser{src: src, opts: opts, tabs: map[domain.TabID]*tab{}, bySession: map[string]*tab{}}
}

// CDP methods and events this client uses.
const (
	mCreateTarget   = "Target.createTarget"
	mAttach         = "Target.attachToTarget"
	mCloseTarget    = "Target.closeTarget"
	mNavigate       = "Page.navigate"
	mScreenshot     = "Page.captureScreenshot"
	mEvaluate       = "Runtime.evaluate"
	mMouse          = "Input.dispatchMouseEvent"
	mKey            = "Input.dispatchKeyEvent"
	evConsole       = "Runtime.consoleAPICalled"
	evException     = "Runtime.exceptionThrown"
	evRequest       = "Network.requestWillBeSent"
	evResponse      = "Network.responseReceived"
	evFailed        = "Network.loadingFailed"
	evDetached      = "Target.detachedFromTarget"
	blankPage       = "about:blank"
	screenshotPNG   = "png"
	levelError      = "error"
	mouseLeft       = "left"
	mouseMoved      = "mouseMoved"
	mousePressed    = "mousePressed"
	mouseReleased   = "mouseReleased"
	mouseWheel      = "mouseWheel"
	keyDown         = "keyDown"
	keyUp           = "keyUp"
	describeTabExpr = "({url: location.href, title: document.title})"
	pType           = "type"
)

// enabled are the domains every tab turns on so its events arrive.
var enabled = []string{"Page.enable", "Runtime.enable", "Network.enable"}

// keyText is the text a named key types, for keys that type any.
var keyText = map[string]string{"Enter": "\r", "Tab": "\t"}

// ensure returns a live connection for one call.
func (b *Browser) ensure(ctx context.Context) (*Conn, func(), error) {
	ep, release, err := b.src.Acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if b.conn != nil && (b.gen != ep.Generation || !b.conn.Alive()) {
		b.dropLocked()
	}
	if b.conn == nil {
		c, err := Dial(ctx, ep.URL, ep.Token, b.opts.MaxMessage, b.onEvent)
		if err != nil {
			release()
			return nil, nil, err
		}
		b.conn, b.gen, b.handle = c, ep.Generation, func() {}
		if b.opts.Handles != nil {
			b.handle = b.opts.Handles.Handle()
		}
	}
	return b.conn, release, nil
}

// dropLocked closes the connection; its tabs died with it.
func (b *Browser) dropLocked() {
	_ = b.conn.Close()
	b.handle()
	b.conn = nil
	b.tabsMu.Lock()
	clear(b.tabs)
	clear(b.bySession)
	b.order = nil
	b.tabsMu.Unlock()
}

// session returns the CDP session of a tab.
func (b *Browser) session(id domain.TabID) (*tab, error) {
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	t, ok := b.tabs[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ports.ErrNoTab, id)
	}
	return t, nil
}

// call runs one method on a tab's session.
func (b *Browser) call(ctx context.Context, id domain.TabID, method string, params, result any) error {
	c, release, err := b.ensure(ctx)
	if err != nil {
		return err
	}
	defer release()
	t, err := b.session(id)
	if err != nil {
		return err
	}
	return c.Call(ctx, t.session, method, params, result)
}

// Tabs implements ports.Browser.
func (b *Browser) Tabs(context.Context) ([]ports.Tab, error) {
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	out := make([]ports.Tab, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, b.tabs[id].info)
	}
	return out, nil
}

// NewTab implements ports.Browser.
func (b *Browser) NewTab(ctx context.Context, url string) (ports.Tab, error) {
	c, release, err := b.ensure(ctx)
	if err != nil {
		return ports.Tab{}, err
	}
	defer release()
	var target struct {
		TargetID domain.TabID `json:"targetId"`
	}
	if err := c.Call(ctx, "", mCreateTarget, map[string]any{"url": blankPage}, &target); err != nil {
		return ports.Tab{}, err
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.Call(ctx, "", mAttach, map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		return ports.Tab{}, err
	}
	t := newTab(target.TargetID, attached.SessionID, b.opts)
	b.tabsMu.Lock()
	b.tabs[t.info.ID] = t
	b.bySession[t.session] = t
	b.order = append(b.order, t.info.ID)
	b.tabsMu.Unlock()
	for _, m := range enabled {
		if err := c.Call(ctx, t.session, m, nil, nil); err != nil {
			return t.info, err
		}
	}
	if url == "" {
		return b.describe(ctx, c, t)
	}
	return b.navigate(ctx, c, t, url)
}

// CloseTab implements ports.Browser.
func (b *Browser) CloseTab(ctx context.Context, id domain.TabID) error {
	c, release, err := b.ensure(ctx)
	if err != nil {
		return err
	}
	defer release()
	t, err := b.session(id)
	if err != nil {
		return err
	}
	b.forget(t)
	return c.Call(ctx, "", mCloseTarget, map[string]any{"targetId": id}, nil)
}

func (b *Browser) forget(t *tab) {
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	b.removeLocked(t)
}

// removeLocked drops a tab from the table; tabsMu is held.
func (b *Browser) removeLocked(t *tab) {
	delete(b.tabs, t.info.ID)
	delete(b.bySession, t.session)
	b.order = slices.DeleteFunc(b.order, func(id domain.TabID) bool { return id == t.info.ID })
}

// Navigate implements ports.Browser.
func (b *Browser) Navigate(ctx context.Context, id domain.TabID, url string) (ports.Tab, error) {
	c, release, err := b.ensure(ctx)
	if err != nil {
		return ports.Tab{}, err
	}
	defer release()
	t, err := b.session(id)
	if err != nil {
		return ports.Tab{}, err
	}
	return b.navigate(ctx, c, t, url)
}

// ErrNavigate is a page that failed to load.
var ErrNavigate = errors.New("navigation failed")

func (b *Browser) navigate(ctx context.Context, c *Conn, t *tab, url string) (ports.Tab, error) {
	var res struct {
		ErrorText string `json:"errorText"`
	}
	if err := c.Call(ctx, t.session, mNavigate, map[string]any{"url": url}, &res); err != nil {
		return t.snapshot(&b.tabsMu), err
	}
	if res.ErrorText != "" {
		return t.snapshot(&b.tabsMu), fmt.Errorf("%w: %s", ErrNavigate, res.ErrorText)
	}
	return b.describe(ctx, c, t)
}

// describe refreshes a tab's URL and title from the page.
func (b *Browser) describe(ctx context.Context, c *Conn, t *tab) (ports.Tab, error) {
	raw, err := evaluate(ctx, c, t.session, describeTabExpr)
	if err != nil {
		return t.snapshot(&b.tabsMu), err
	}
	var d struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return t.snapshot(&b.tabsMu), err
	}
	b.tabsMu.Lock()
	t.info.URL, t.info.Title = d.URL, d.Title
	info := t.info
	b.tabsMu.Unlock()
	return info, nil
}

// Evaluate implements ports.Browser.
func (b *Browser) Evaluate(ctx context.Context, id domain.TabID, expr string) (json.RawMessage, error) {
	c, release, err := b.ensure(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	t, err := b.session(id)
	if err != nil {
		return nil, err
	}
	return evaluate(ctx, c, t.session, expr)
}

// ErrScript is an exception thrown by evaluated JavaScript.
var ErrScript = errors.New("script error")

// null is JSON null, the value of an expression without one.
var null = json.RawMessage("null")

func evaluate(ctx context.Context, c *Conn, session, expr string) (json.RawMessage, error) {
	var res struct {
		Result struct {
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	params := map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true}
	if err := c.Call(ctx, session, mEvaluate, params, &res); err != nil {
		return nil, err
	}
	if e := res.ExceptionDetails; e != nil {
		msg := e.Text
		if e.Exception != nil && e.Exception.Description != "" {
			msg = e.Exception.Description
		}
		return nil, fmt.Errorf("%w: %s", ErrScript, msg)
	}
	if len(res.Result.Value) == 0 {
		return null, nil
	}
	return integralNumbers(res.Result.Value), nil
}

// Screenshot implements ports.Browser.
func (b *Browser) Screenshot(ctx context.Context, id domain.TabID) ([]byte, error) {
	var res struct {
		Data string `json:"data"`
	}
	if err := b.call(ctx, id, mScreenshot, map[string]any{"format": screenshotPNG}, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}

// Click implements ports.Browser.
func (b *Browser) Click(ctx context.Context, id domain.TabID, p ports.Point) error {
	for _, typ := range []string{mouseMoved, mousePressed, mouseReleased} {
		ev := map[string]any{pType: typ, "x": p.X, "y": p.Y}
		if typ != mouseMoved {
			ev["button"], ev["clickCount"] = mouseLeft, 1
		}
		if err := b.call(ctx, id, mMouse, ev, nil); err != nil {
			return err
		}
	}
	return nil
}

// Type implements ports.Browser.
func (b *Browser) Type(ctx context.Context, id domain.TabID, text string) error {
	for _, r := range text {
		s := string(r)
		if err := b.press(ctx, id, s, s); err != nil {
			return err
		}
	}
	return nil
}

// Key implements ports.Browser.
func (b *Browser) Key(ctx context.Context, id domain.TabID, key string) error {
	return b.press(ctx, id, key, keyText[key])
}

func (b *Browser) press(ctx context.Context, id domain.TabID, key, text string) error {
	down := map[string]any{pType: keyDown, "key": key}
	if text != "" {
		down["text"] = text
	}
	if err := b.call(ctx, id, mKey, down, nil); err != nil {
		return err
	}
	return b.call(ctx, id, mKey, map[string]any{pType: keyUp, "key": key}, nil)
}

// Scroll implements ports.Browser.
func (b *Browser) Scroll(ctx context.Context, id domain.TabID, p, delta ports.Point) error {
	ev := map[string]any{pType: mouseWheel, "x": p.X, "y": p.Y, "deltaX": delta.X, "deltaY": delta.Y}
	return b.call(ctx, id, mMouse, ev, nil)
}

// Console implements ports.Browser.
func (b *Browser) Console(_ context.Context, id domain.TabID) ([]ports.ConsoleEntry, error) {
	t, err := b.session(id)
	if err != nil {
		return nil, err
	}
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	return t.console.items(), nil
}

// Network implements ports.Browser.
func (b *Browser) Network(_ context.Context, id domain.TabID) ([]ports.NetworkEntry, error) {
	t, err := b.session(id)
	if err != nil {
		return nil, err
	}
	b.tabsMu.Lock()
	defer b.tabsMu.Unlock()
	out := make([]ports.NetworkEntry, 0, t.network.len())
	for _, e := range t.network.items() {
		out = append(out, *e.entry)
	}
	return out, nil
}

// Close drops the connection.
func (b *Browser) Close() error {
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if b.conn != nil {
		b.dropLocked()
	}
	return nil
}
