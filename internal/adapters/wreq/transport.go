// Package wreq implements ports.Transport with one shared Python process
// running wreq (docs/adr/0002). The process starts on the first request,
// multiplexes every request over framed stdio, forwards response bytes
// the moment they arrive, exits after an idle timeout and restarts on
// the next request if it dies.
package wreq

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Options configures the transport.
type Options struct {
	Python string // interpreter
	// Interpreter, when set, picks the interpreter at every start instead
	// of Python, so a Python environment provisioned while the CLI runs
	// is used from the next start on.
	Interpreter    func() string
	Args           []string // arguments after the interpreter
	Env            []string // extra environment, KEY=VALUE
	Dir            string   // working directory
	StartTimeout   time.Duration
	IdleTimeout    time.Duration
	RequestTimeout time.Duration
	ShutdownGrace  time.Duration
	StreamBuffer   int
}

// Transport is the shared sidecar client.
type Transport struct {
	opts Options
	// life bounds every sidecar process; Close cancels it after the
	// graceful stop, so no process outlives the transport.
	life   context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	proc     *process
	nextID   uint32
	inFlight int
	idle     *time.Timer
	closed   bool
	starts   int
}

var _ ports.Transport = (*Transport)(nil)

// New returns a transport; no process starts until the first request.
func New(opts Options) *Transport {
	life, cancel := context.WithCancel(context.Background())
	return &Transport{opts: opts, life: life, cancel: cancel}
}

// readBuffer sizes the reader over the sidecar's stdout.
const readBuffer = 64 << 10

// acquire returns a live process and a fresh stream id, starting the
// sidecar if none runs.
func (t *Transport) acquire() (*process, uint32, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, 0, &ports.TransportError{Kind: ports.TransportCancelled, Msg: "transport closed"}
	}
	if t.idle != nil {
		t.idle.Stop()
		t.idle = nil
	}
	if t.proc != nil {
		select {
		case <-t.proc.done:
			t.proc = nil
		default:
		}
	}
	if t.proc == nil {
		p, err := spawn(t.life, t.opts, readBuffer)
		if err != nil {
			return nil, 0, err
		}
		t.proc = p
		t.starts++
	}
	t.nextID++
	t.inFlight++
	return t.proc, t.nextID, nil
}

// Start starts the sidecar if none runs and returns the wreq version it
// reported in its handshake. The process then idles out as usual.
func (t *Transport) Start() (string, error) {
	p, _, err := t.acquire()
	if err != nil {
		return "", err
	}
	t.release(p)
	return p.wreq, nil
}

// release ends a request and arms the idle timer when none remain.
func (t *Transport) release(p *process) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.inFlight--
	if t.inFlight > 0 || t.closed || t.proc != p {
		return
	}
	t.idle = time.AfterFunc(t.opts.IdleTimeout, func() { t.stopIdle(p) })
}

func (t *Transport) stopIdle(p *process) {
	t.mu.Lock()
	if t.proc != p || t.inFlight > 0 {
		t.mu.Unlock()
		return
	}
	t.proc = nil
	t.idle = nil
	t.mu.Unlock()
	p.stop(t.opts.ShutdownGrace)
}

// Do sends req and returns once the response head arrives. The body
// streams; the caller must close it.
func (t *Transport) Do(ctx context.Context, req ports.HTTPRequest) (*ports.HTTPResponse, error) {
	p, id, err := t.acquire()
	if err != nil {
		return nil, err
	}
	s := p.register(id, t.opts.StreamBuffer)
	b := &body{t: t, p: p, s: s, ctx: ctx}
	payload, err := requestPayload(t.meta(ctx, req), req.Body)
	if err != nil {
		b.finish()
		return nil, &ports.TransportError{Kind: ports.TransportProtocol, Msg: err.Error()}
	}
	if err := p.send(frame{typ: frameRequest, stream: id, payload: payload}); err != nil {
		b.finish()
		return nil, err
	}
	ev, err := b.next()
	if err != nil {
		b.abort()
		return nil, err
	}
	if ev.typ != frameHead {
		b.abort()
		return nil, &ports.TransportError{Kind: ports.TransportProtocol, Msg: "expected head, got " + ev.typ.String()}
	}
	var head headMeta
	if err := json.Unmarshal(ev.payload, &head); err != nil {
		b.abort()
		return nil, &ports.TransportError{Kind: ports.TransportProtocol, Msg: err.Error()}
	}
	h := make(http.Header, len(head.Headers))
	for _, kv := range head.Headers {
		h.Add(kv[0], kv[1])
	}
	return &ports.HTTPResponse{Status: head.Status, Header: h, Body: b}, nil
}

// meta builds request metadata; the timeout is the configured request
// timeout or the context deadline, whichever comes first.
func (t *Transport) meta(ctx context.Context, req ports.HTTPRequest) requestMeta {
	m := requestMeta{Method: req.Method, URL: req.URL}
	for k, vs := range req.Header {
		for _, v := range vs {
			m.Headers = append(m.Headers, [2]string{k, v})
		}
	}
	timeout := t.opts.RequestTimeout
	if dl, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(dl))
	}
	m.TimeoutMS = max(timeout.Milliseconds(), 1)
	return m
}

// Close stops the sidecar. In-flight requests fail.
func (t *Transport) Close() error {
	t.mu.Lock()
	t.closed = true
	if t.idle != nil {
		t.idle.Stop()
		t.idle = nil
	}
	p := t.proc
	t.proc = nil
	t.mu.Unlock()
	if p != nil {
		p.stop(t.opts.ShutdownGrace)
	}
	t.cancel()
	return nil
}

// Stats is a point-in-time view of the transport.
type Stats struct {
	Running  bool
	InFlight int
	Starts   int
}

// Stats reports whether a sidecar runs, open requests and lifetime starts.
func (t *Transport) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	running := t.proc != nil
	if running {
		select {
		case <-t.proc.done:
			running = false
		default:
		}
	}
	return Stats{Running: running, InFlight: t.inFlight, Starts: t.starts}
}

// body streams a response. Each Read returns as soon as a frame arrives.
type body struct {
	t       *Transport
	p       *process
	s       *stream
	ctx     context.Context
	pending []byte
	err     error
	once    sync.Once
}

func (b *body) next() (event, error) {
	select {
	case ev := <-b.s.events:
		if ev.typ == frameError {
			return ev, decodeError(ev.payload)
		}
		return ev, nil
	case <-b.ctx.Done():
		return event{}, &ports.TransportError{Kind: ports.TransportCancelled, Msg: b.ctx.Err().Error()}
	case <-b.p.done:
		// Frames that arrived before the exit still count.
		select {
		case ev := <-b.s.events:
			if ev.typ == frameError {
				return ev, decodeError(ev.payload)
			}
			return ev, nil
		default:
			return event{}, b.p.exited()
		}
	}
}

func decodeError(payload []byte) error {
	var m errorMeta
	if err := json.Unmarshal(payload, &m); err != nil {
		return &ports.TransportError{Kind: ports.TransportProtocol, Msg: "bad error frame"}
	}
	kind, err := ports.ParseTransportErrorKind(m.Kind)
	if err != nil {
		kind = ports.TransportInternal
	}
	return &ports.TransportError{Kind: kind, Msg: m.Message}
}

func (b *body) Read(dst []byte) (int, error) {
	for len(b.pending) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		ev, err := b.next()
		switch {
		case err != nil:
			b.err = err
			b.abort()
		case ev.typ == frameData:
			b.pending = ev.payload
		case ev.typ == frameEnd:
			b.err = io.EOF
			b.finish()
		default:
			b.err = &ports.TransportError{Kind: ports.TransportProtocol, Msg: "unexpected " + ev.typ.String()}
			b.abort()
		}
	}
	n := copy(dst, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

// Close ends the response; an unfinished stream is cancelled upstream.
func (b *body) Close() error {
	if b.err == nil {
		b.err = fmt.Errorf("wreq: read after close: %w", io.ErrClosedPipe)
		b.abort()
	}
	return nil
}

// abort cancels the request in the sidecar, then finishes.
func (b *body) abort() {
	b.once.Do(func() {
		_ = b.p.send(frame{typ: frameCancel, stream: b.s.id})
		b.done()
	})
}

func (b *body) finish() { b.once.Do(b.done) }

func (b *body) done() {
	b.p.unregister(b.s)
	b.t.release(b.p)
}
