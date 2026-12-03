package cdp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func dialFake(t *testing.T, s *fakeServer, maxMessage int64, events chan Event) *Conn {
	t.Helper()
	c, err := Dial(context.Background(), s.url(), testToken, maxMessage, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	// One round trip so the server has registered the connection.
	if err := c.Call(context.Background(), "", "Browser.getVersion", nil, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFragmentedMessagesAndPings(t *testing.T) {
	s := newFakeServer(t)
	events := make(chan Event, 1)
	dialFake(t, s, maxMsg, events)
	big := `{"method":"Page.loadEventFired","params":{"pad":"` + strings.Repeat("x", 70000) + `"}}`
	s.mu.Lock()
	fc := s.conns[0]
	s.mu.Unlock()
	if err := fc.write(opText, []byte(big[:10]), false); err != nil {
		t.Fatal(err)
	}
	if err := fc.write(opPing, []byte("hi"), true); err != nil {
		t.Fatal(err)
	}
	if err := fc.write(opContinuation, []byte(big[10:]), true); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Method != "Page.loadEventFired" || len(e.Params) < 70000 {
			t.Fatalf("event = %s (%d bytes)", e.Method, len(e.Params))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fragmented event never arrived")
	}
}

func TestOversizedMessageClosesTheConnection(t *testing.T) {
	s := newFakeServer(t)
	const limit = 256
	c := dialFake(t, s, limit, make(chan Event, 1))
	s.emit("", "Big.event", map[string]any{"pad": strings.Repeat("x", limit)})
	deadline := time.Now().Add(2 * time.Second)
	for c.Alive() {
		if time.Now().After(deadline) {
			t.Fatal("connection survived an oversized message")
		}
		time.Sleep(time.Millisecond)
	}
	if err := c.Call(context.Background(), "", "Browser.getVersion", nil, nil); !errors.Is(err, ErrClosed) || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want ErrClosed (too large)", err)
	}
}

func TestPendingCallsFailWhenTheConnectionDrops(t *testing.T) {
	s := newFakeServer(t)
	block := make(chan struct{})
	s.handle("Slow.call", func(fakeCall) (any, *Error) {
		<-block
		return nil, nil
	})
	c := dialFake(t, s, maxMsg, make(chan Event, 1))
	errc := make(chan error, 1)
	go func() { errc <- c.Call(context.Background(), "", "Slow.call", nil, nil) }()
	time.Sleep(10 * time.Millisecond)
	s.dropAll()
	close(block)
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("err = %v, want ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending call hung")
	}
}

func TestAcceptKey(t *testing.T) {
	// The example from RFC 6455, section 1.3.
	if got := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("accept = %q", got)
	}
}
