package cdp

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
)

// fakeServer is a CDP endpoint on loopback: the server side of the
// WebSocket handshake and framing, and a handler per method. It stands
// in for obscura in tests.
type fakeServer struct {
	t     *testing.T
	ln    net.Listener
	token string

	mu       sync.Mutex
	handlers map[string]func(call fakeCall) (any, *Error)
	calls    []fakeCall
	conns    []*fakeConn
	wg       sync.WaitGroup
}

// fakeCall is one received call.
type fakeCall struct {
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Session string          `json:"sessionId"`
	Params  json.RawMessage `json:"params"`
}

type fakeConn struct {
	c   net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{t: t, ln: ln, token: testToken, handlers: map[string]func(fakeCall) (any, *Error){}}
	s.wg.Go(s.accept)
	t.Cleanup(s.close)
	return s
}

func (s *fakeServer) url() string { return "ws://" + s.ln.Addr().String() + "/devtools/browser" }

func (s *fakeServer) handle(method string, h func(fakeCall) (any, *Error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[method] = h
}

func (s *fakeServer) received() []fakeCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fakeCall(nil), s.calls...)
}

func (s *fakeServer) close() {
	_ = s.ln.Close()
	s.mu.Lock()
	for _, c := range s.conns {
		_ = c.c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// dropAll cuts every connection, as a crashed obscura would.
func (s *fakeServer) dropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.c.Close()
	}
}

func (s *fakeServer) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		fc := &fakeConn{c: c, r: bufio.NewReader(c)}
		s.mu.Lock()
		s.conns = append(s.conns, fc)
		s.mu.Unlock()
		s.wg.Go(func() { s.serve(fc) })
	}
}

func (s *fakeServer) serve(fc *fakeConn) {
	defer fc.c.Close()
	if !s.upgrade(fc) {
		return
	}
	for {
		msg, op, err := fc.readFrame()
		if err != nil || op == opClose {
			return
		}
		var call fakeCall
		if json.Unmarshal(msg, &call) != nil {
			continue
		}
		s.mu.Lock()
		s.calls = append(s.calls, call)
		h := s.handlers[call.Method]
		s.mu.Unlock()
		reply := map[string]any{"id": call.ID}
		if call.Session != "" {
			reply["sessionId"] = call.Session
		}
		reply["result"] = map[string]any{}
		if h != nil {
			res, cdpErr := h(call)
			if cdpErr != nil {
				delete(reply, "result")
				reply["error"] = cdpErr
			} else {
				reply["result"] = res
			}
		}
		if err := fc.send(reply); err != nil {
			return
		}
	}
}

func (s *fakeServer) upgrade(fc *fakeConn) bool {
	tp := textproto.NewReader(fc.r)
	if _, err := tp.ReadLine(); err != nil {
		return false
	}
	h, err := tp.ReadMIMEHeader()
	if err != nil {
		return false
	}
	if s.token != "" && h.Get("Authorization") != "Bearer "+s.token {
		_, _ = io.WriteString(fc.c, "HTTP/1.1 401 Unauthorized\r\n\r\n")
		return false
	}
	_, err = fmt.Fprintf(fc.c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		acceptKey(h.Get("Sec-WebSocket-Key")))
	return err == nil
}

// emit sends an event to every connection.
func (s *fakeServer) emit(session, method string, params any) {
	s.mu.Lock()
	conns := append([]*fakeConn(nil), s.conns...)
	s.mu.Unlock()
	ev := map[string]any{"method": method, "params": params}
	if session != "" {
		ev["sessionId"] = session
	}
	for _, c := range conns {
		_ = c.send(ev)
	}
}

func (fc *fakeConn) send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return fc.write(opText, raw, true)
}

// write sends an unmasked server frame.
func (fc *fakeConn) write(op byte, payload []byte, fin bool) error {
	b0 := op
	if fin {
		b0 |= finBit
	}
	hdr := []byte{b0}
	switch n := len(payload); {
	case n <= maxLen7:
		hdr = append(hdr, byte(n))
	case n <= maxLen16:
		hdr = append(hdr, len16)
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr = append(hdr, len64)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	fc.wmu.Lock()
	defer fc.wmu.Unlock()
	_, err := fc.c.Write(append(hdr, payload...))
	return err
}

// readFrame reads one masked client frame.
func (fc *fakeConn) readFrame() ([]byte, byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(fc.r, h[:]); err != nil {
		return nil, 0, err
	}
	if h[1]&maskBit == 0 {
		return nil, 0, fmt.Errorf("client frame not masked")
	}
	n := uint64(h[1] & lenMask)
	switch n {
	case len16:
		var b [2]byte
		if _, err := io.ReadFull(fc.r, b[:]); err != nil {
			return nil, 0, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case len64:
		var b [8]byte
		if _, err := io.ReadFull(fc.r, b[:]); err != nil {
			return nil, 0, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [wsMaskBytes]byte
	if _, err := io.ReadFull(fc.r, mask[:]); err != nil {
		return nil, 0, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(fc.r, p); err != nil {
		return nil, 0, err
	}
	for i := range p {
		p[i] ^= mask[i%wsMaskBytes]
	}
	return p, h[0] & opMask, nil
}

// staticSource always hands out one endpoint.
type staticSource struct {
	mu       sync.Mutex
	ep       Endpoint
	acquires int
	held     int
}

func (s *staticSource) Acquire(context.Context) (Endpoint, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquires++
	s.held++
	var once sync.Once
	return s.ep, func() {
		once.Do(func() {
			s.mu.Lock()
			s.held--
			s.mu.Unlock()
		})
	}, nil
}

func (s *staticSource) set(ep Endpoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ep = ep
}

func (s *staticSource) holding() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}

// withTargets makes the fake create and attach targets like obscura.
func withTargets(s *fakeServer) {
	var mu sync.Mutex
	n := 0
	s.handle(mCreateTarget, func(fakeCall) (any, *Error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return map[string]any{"targetId": fmt.Sprintf("T%d", n)}, nil
	})
	s.handle(mAttach, func(c fakeCall) (any, *Error) {
		var p struct {
			TargetID string `json:"targetId"`
			Flatten  bool   `json:"flatten"`
		}
		_ = json.Unmarshal(c.Params, &p)
		if !p.Flatten {
			return nil, &Error{Code: -32000, Message: "only flat sessions"}
		}
		return map[string]any{"sessionId": "S-" + p.TargetID}, nil
	})
	s.handle(mEvaluate, func(c fakeCall) (any, *Error) {
		var p struct {
			Expression string `json:"expression"`
		}
		_ = json.Unmarshal(c.Params, &p)
		if p.Expression == describeTabExpr {
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"url": "https://example.com/", "title": "Example Domain"}}}, nil
		}
		if strings.Contains(p.Expression, "throw") {
			return map[string]any{"result": map[string]any{"type": "object"}, "exceptionDetails": map[string]any{
				"text": "Uncaught", "exception": map[string]any{"description": "Error: boom"},
			}}, nil
		}
		return map[string]any{"result": map[string]any{"type": "number", "value": 42}}, nil
	})
}
