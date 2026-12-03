package wreq

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// stderrTail bounds how much of the sidecar's stderr is kept for error
// messages.
const stderrTail = 4 << 10

// event is one frame routed to a stream.
type event struct {
	typ     frameType
	payload []byte
}

// stream is one in-flight request.
type stream struct {
	id     uint32
	events chan event
	gone   chan struct{} // closed when the stream is unregistered
}

// process is one running sidecar.
type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tail
	wmu    sync.Mutex

	mu      sync.Mutex
	streams map[uint32]*stream

	done    chan struct{} // closed once the process has exited
	exitErr error         // set before done closes
}

func spawn(life context.Context, opts Options, buffer int) (*process, error) {
	cmd := exec.CommandContext(life, opts.Python, opts.Args...) //nolint:gosec // the interpreter path comes from the user's config
	cmd.Dir = opts.Dir
	cmd.Env = append(os.Environ(), opts.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, unavailable(err.Error())
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, unavailable(err.Error())
	}
	p := &process{
		cmd: cmd, stdin: stdin, stderr: &tail{max: stderrTail},
		streams: make(map[uint32]*stream), done: make(chan struct{}),
	}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		return nil, unavailable(fmt.Sprintf("start %s: %v", opts.Python, err))
	}
	hello := make(chan error, 1)
	go p.read(bufio.NewReaderSize(stdout, buffer), hello)
	timer := time.NewTimer(opts.StartTimeout)
	defer timer.Stop()
	select {
	case err := <-hello:
		if err == nil {
			return p, nil
		}
		p.kill()
		<-p.done
		return nil, unavailable(fmt.Sprintf("%v%s", err, p.stderr.suffix()))
	case <-timer.C:
		p.kill()
		<-p.done
		return nil, unavailable("no handshake within " + opts.StartTimeout.String() + p.stderr.suffix())
	}
}

// read routes frames to streams until stdout ends, then reaps the
// process. It is the only goroutine a sidecar owns.
func (p *process) read(r *bufio.Reader, hello chan<- error) {
	defer p.exit()
	f, err := readFrame(r)
	if err != nil {
		hello <- fmt.Errorf("sidecar exited before its handshake: %w", err)
		return
	}
	if err := checkHello(f); err != nil {
		hello <- err
		return
	}
	hello <- nil
	for {
		f, err := readFrame(r)
		if err != nil {
			return
		}
		p.route(f)
	}
}

func checkHello(f frame) error {
	if f.typ != frameHello {
		return fmt.Errorf("sidecar sent %s before its handshake", f.typ)
	}
	var h helloMeta
	if err := json.Unmarshal(f.payload, &h); err != nil {
		return fmt.Errorf("bad handshake: %w", err)
	}
	if h.Protocol != protocolVersion {
		return fmt.Errorf("sidecar speaks protocol %d, want %d", h.Protocol, protocolVersion)
	}
	return nil
}

func (p *process) route(f frame) {
	p.mu.Lock()
	s := p.streams[f.stream]
	p.mu.Unlock()
	if s == nil {
		return // the consumer already left
	}
	select {
	case s.events <- event{typ: f.typ, payload: f.payload}:
	case <-s.gone:
	}
}

func (p *process) exit() {
	_ = p.stdin.Close()
	err := p.cmd.Wait()
	if err == nil {
		err = errors.New("sidecar exited")
	}
	p.exitErr = fmt.Errorf("%w%s", err, p.stderr.suffix())
	close(p.done)
}

func (p *process) register(id uint32, buffer int) *stream {
	s := &stream{id: id, events: make(chan event, buffer), gone: make(chan struct{})}
	p.mu.Lock()
	p.streams[id] = s
	p.mu.Unlock()
	return s
}

func (p *process) unregister(s *stream) {
	p.mu.Lock()
	if p.streams[s.id] == s {
		delete(p.streams, s.id)
		close(s.gone)
	}
	p.mu.Unlock()
}

func (p *process) send(f frame) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	if _, err := p.stdin.Write(f.encode()); err != nil {
		return &ports.TransportError{Kind: ports.TransportExited, Msg: err.Error()}
	}
	return nil
}

// stop asks the sidecar to exit by closing its stdin, then kills it if it
// is still running after grace.
func (p *process) stop(grace time.Duration) {
	_ = p.stdin.Close()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
		p.kill()
		<-p.done
	}
}

func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

// exited returns the error for streams cut off by the process exiting.
func (p *process) exited() error {
	return &ports.TransportError{Kind: ports.TransportExited, Msg: p.exitErr.Error()}
}

func unavailable(msg string) error {
	return &ports.TransportError{Kind: ports.TransportUnavailable, Msg: msg}
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(b), nil
}

func (t *tail) suffix() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.buf) == 0 {
		return ""
	}
	return ": " + string(t.buf)
}
