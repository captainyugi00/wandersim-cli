package cdp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	testToken = "secret-token"
	maxMsg    = 1 << 20
)

func setup(t *testing.T) (*fakeServer, *staticSource, *Browser) {
	t.Helper()
	s := newFakeServer(t)
	withTargets(s)
	src := &staticSource{ep: Endpoint{URL: s.url(), Token: testToken, Generation: 1}}
	b := New(src, Options{MaxMessage: maxMsg, ConsoleBuffer: 3, NetworkBuffer: 2})
	t.Cleanup(func() { _ = b.Close() })
	return s, src, b
}

func methods(calls []fakeCall) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Method)
	}
	return out
}

func TestNewTabAttachesAndNavigates(t *testing.T) {
	s, src, b := setup(t)
	tab, err := b.NewTab(context.Background(), "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	want := ports.Tab{ID: "T1", URL: "https://example.com/", Title: "Example Domain"}
	if tab != want {
		t.Fatalf("tab = %+v, want %+v", tab, want)
	}
	got := methods(s.received())
	wantCalls := []string{mCreateTarget, mAttach, "Page.enable", "Runtime.enable", "Network.enable", mNavigate, mEvaluate}
	if !slices.Equal(got, wantCalls) {
		t.Fatalf("calls = %v, want %v", got, wantCalls)
	}
	for _, c := range s.received()[2:] {
		if c.Session != "S-T1" {
			t.Fatalf("%s sent on session %q", c.Method, c.Session)
		}
	}
	tabs, _ := b.Tabs(context.Background())
	if len(tabs) != 1 || tabs[0] != want {
		t.Fatalf("tabs = %+v", tabs)
	}
	if src.holding() != 0 {
		t.Fatalf("%d acquires not released", src.holding())
	}
}

func TestTokenIsRequired(t *testing.T) {
	s := newFakeServer(t)
	b := New(&staticSource{ep: Endpoint{URL: s.url(), Token: "wrong"}}, Options{MaxMessage: maxMsg})
	defer b.Close()
	if _, err := b.NewTab(context.Background(), ""); !errors.Is(err, ErrHandshake) {
		t.Fatalf("err = %v, want ErrHandshake", err)
	}
}

func TestRefusesRemoteEndpoints(t *testing.T) {
	for _, url := range []string{"ws://example.com:9222/devtools/browser", "ws://10.0.0.1:9222/", "wss://127.0.0.1:9222/"} {
		_, err := Dial(context.Background(), url, "", maxMsg, nil)
		if !errors.Is(err, ErrNotLoopback) && !errors.Is(err, ErrHandshake) {
			t.Errorf("%s: err = %v", url, err)
		}
	}
	if _, err := Dial(context.Background(), "ws://10.0.0.1:9222/", "", maxMsg, nil); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("private address: err = %v", err)
	}
}

func TestEvaluate(t *testing.T) {
	_, _, b := setup(t)
	ctx := context.Background()
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := b.Evaluate(ctx, tab.ID, "6*7")
	if err != nil || string(v) != "42" {
		t.Fatalf("value = %s, %v", v, err)
	}
	if _, err := b.Evaluate(ctx, tab.ID, "throw new Error('boom')"); !errors.Is(err, ErrScript) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want ErrScript with the message", err)
	}
	if _, err := b.Evaluate(ctx, "nope", "1"); !errors.Is(err, ports.ErrNoTab) {
		t.Fatalf("err = %v, want ErrNoTab", err)
	}
}

func TestScreenshot(t *testing.T) {
	s, _, b := setup(t)
	png := []byte("\x89PNG fake")
	s.handle(mScreenshot, func(fakeCall) (any, *Error) {
		return map[string]any{"data": base64.StdEncoding.EncodeToString(png)}, nil
	})
	tab, err := b.NewTab(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Screenshot(context.Background(), tab.ID)
	if err != nil || string(got) != string(png) {
		t.Fatalf("screenshot = %q, %v", got, err)
	}
}

func TestInput(t *testing.T) {
	s, _, b := setup(t)
	ctx := context.Background()
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	before := len(s.received())
	if err := b.Click(ctx, tab.ID, ports.Point{X: 10, Y: 20}); err != nil {
		t.Fatal(err)
	}
	if err := b.Type(ctx, tab.ID, "hé"); err != nil {
		t.Fatal(err)
	}
	if err := b.Key(ctx, tab.ID, "Enter"); err != nil {
		t.Fatal(err)
	}
	if err := b.Scroll(ctx, tab.ID, ports.Point{X: 1, Y: 2}, ports.Point{Y: 300}); err != nil {
		t.Fatal(err)
	}
	type input struct {
		Type   string  `json:"type"`
		X      float64 `json:"x"`
		Button string  `json:"button"`
		Key    string  `json:"key"`
		Text   string  `json:"text"`
		DeltaY float64 `json:"deltaY"`
	}
	calls := s.received()[before:]
	got := make([]input, 0, len(calls))
	for _, c := range calls {
		var in input
		_ = json.Unmarshal(c.Params, &in)
		got = append(got, in)
	}
	want := []input{
		{Type: mouseMoved, X: 10},
		{Type: mousePressed, X: 10, Button: mouseLeft},
		{Type: mouseReleased, X: 10, Button: mouseLeft},
		{Type: keyDown, Key: "h", Text: "h"},
		{Type: keyUp, Key: "h"},
		{Type: keyDown, Key: "é", Text: "é"},
		{Type: keyUp, Key: "é"},
		{Type: keyDown, Key: "Enter", Text: "\r"},
		{Type: keyUp, Key: "Enter"},
		{Type: mouseWheel, X: 1, DeltaY: 300},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("input =\n%+v\nwant\n%+v", got, want)
	}
}

func TestConsoleAndNetworkAreKeptBounded(t *testing.T) {
	s, _, b := setup(t)
	ctx := context.Background()
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"one", "two", "three", "four"} {
		s.emit("S-T1", evConsole, map[string]any{"type": "log", "args": []any{map[string]any{"type": "string", "value": text}, map[string]any{"type": "number", "value": 1}}})
	}
	s.emit("S-T1", evException, map[string]any{"exceptionDetails": map[string]any{"text": "Uncaught", "exception": map[string]any{"description": "TypeError: x"}}})
	s.emit("S-T1", evRequest, map[string]any{"requestId": "r1", "type": "Document", "request": map[string]any{"url": "https://a/", "method": "GET"}})
	s.emit("S-T1", evRequest, map[string]any{"requestId": "r2", "type": "XHR", "request": map[string]any{"url": "https://b/", "method": "POST"}})
	s.emit("S-T1", evRequest, map[string]any{"requestId": "r3", "type": "Image", "request": map[string]any{"url": "https://c/", "method": "GET"}})
	s.emit("S-T1", evResponse, map[string]any{"requestId": "r2", "response": map[string]any{"status": 201}})
	s.emit("S-T1", evFailed, map[string]any{"requestId": "r3", "errorText": "net::ERR_BLOCKED"})
	s.emit("S-T1", evResponse, map[string]any{"requestId": "r1", "response": map[string]any{"status": 200}}) // evicted: ignored
	s.emit("other", evConsole, map[string]any{"type": "log", "args": []any{}})                               // unknown session
	// A round trip after the events guarantees the reader handled them.
	if _, err := b.Evaluate(ctx, tab.ID, "1"); err != nil {
		t.Fatal(err)
	}
	console, _ := b.Console(ctx, tab.ID)
	wantConsole := []ports.ConsoleEntry{{Level: "log", Text: "three 1"}, {Level: "log", Text: "four 1"}, {Level: levelError, Text: "TypeError: x"}}
	if !slices.Equal(console, wantConsole) {
		t.Fatalf("console = %+v", console)
	}
	network, _ := b.Network(ctx, tab.ID)
	wantNet := []ports.NetworkEntry{
		{Method: "POST", URL: "https://b/", Status: 201, Type: "XHR"},
		{Method: "GET", URL: "https://c/", Type: "Image", Failed: "net::ERR_BLOCKED"},
	}
	if !slices.Equal(network, wantNet) {
		t.Fatalf("network = %+v", network)
	}
}

func TestReconnectsWhenObscuraRestarts(t *testing.T) {
	_, src, b := setup(t)
	ctx := context.Background()
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	// The process died and a new one runs on a new endpoint.
	s2 := newFakeServer(t)
	withTargets(s2)
	src.set(Endpoint{URL: s2.url(), Token: testToken, Generation: 2})
	if _, err := b.Evaluate(ctx, tab.ID, "1"); !errors.Is(err, ports.ErrNoTab) {
		t.Fatalf("old tab survived a restart: %v", err)
	}
	if _, err := b.NewTab(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if len(s2.received()) == 0 {
		t.Fatal("did not reconnect to the new endpoint")
	}
}

func TestReconnectsAfterDroppedConnection(t *testing.T) {
	s, _, b := setup(t)
	ctx := context.Background()
	if _, err := b.NewTab(ctx, ""); err != nil {
		t.Fatal(err)
	}
	b.connMu.Lock()
	c := b.conn
	b.connMu.Unlock()
	s.dropAll()
	<-c.done // the reader saw the drop
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatalf("no reconnect: %v", err)
	}
	// The dead connection's tab went with it; only the new one is left.
	if tabs, _ := b.Tabs(ctx); len(tabs) != 1 || tabs[0].ID != tab.ID {
		t.Fatalf("tabs = %+v", tabs)
	}
}

func TestCDPErrorAnswer(t *testing.T) {
	s, _, b := setup(t)
	s.handle(mNavigate, func(fakeCall) (any, *Error) { return nil, &Error{Code: -32602, Message: "invalid url"} })
	tab, err := b.NewTab(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Navigate(context.Background(), tab.ID, "bad")
	var cdpErr *Error
	if !errors.As(err, &cdpErr) || cdpErr.Method != mNavigate || cdpErr.Code != -32602 {
		t.Fatalf("err = %v", err)
	}
	s.handle(mNavigate, func(fakeCall) (any, *Error) { return map[string]any{"errorText": "net::ERR_NAME_NOT_RESOLVED"}, nil })
	if _, err := b.Navigate(context.Background(), tab.ID, "https://nowhere.invalid"); !errors.Is(err, ErrNavigate) {
		t.Fatalf("err = %v, want ErrNavigate", err)
	}
}

func TestCloseTab(t *testing.T) {
	s, _, b := setup(t)
	ctx := context.Background()
	tab, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.CloseTab(ctx, tab.ID); err != nil {
		t.Fatal(err)
	}
	if tabs, _ := b.Tabs(ctx); len(tabs) != 0 {
		t.Fatalf("tabs = %+v", tabs)
	}
	if c := s.received(); c[len(c)-1].Method != mCloseTarget {
		t.Fatalf("last call %s", c[len(c)-1].Method)
	}
	if err := b.CloseTab(ctx, tab.ID); !errors.Is(err, ports.ErrNoTab) {
		t.Fatalf("err = %v", err)
	}
	// A target the browser detaches on its own goes too.
	tab2, err := b.NewTab(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	s.emit("", evDetached, map[string]any{"sessionId": "S-" + string(tab2.ID)})
	waitTabs(t, b, 0)
}

func waitTabs(t *testing.T, b *Browser, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		tabs, _ := b.Tabs(context.Background())
		if len(tabs) == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tabs = %d, want %d", len(tabs), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCallHonoursContext(t *testing.T) {
	s, _, b := setup(t)
	block := make(chan struct{})
	defer close(block)
	s.handle(mScreenshot, func(fakeCall) (any, *Error) {
		<-block
		return map[string]any{}, nil
	})
	tab, err := b.NewTab(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.Screenshot(ctx, tab.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
