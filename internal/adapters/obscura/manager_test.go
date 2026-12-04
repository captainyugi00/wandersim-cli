package obscura

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// fakeStarter stands in for obscura: it listens on the port it is told
// to, like `obscura serve` does, and records every start.
type fakeStarter struct {
	mu       sync.Mutex
	commands []Command
	procs    []*fakeProc
	// listen false simulates a process that never opens its port.
	noListen bool
	// exitAtOnce simulates a process that dies during startup.
	exitAtOnce bool
	err        error
}

func (f *fakeStarter) Start(life context.Context, c Command) (Process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, c)
	if f.err != nil {
		return nil, f.err
	}
	p := &fakeProc{done: make(chan struct{})}
	f.procs = append(f.procs, p)
	if f.exitAtOnce {
		p.exit(errors.New("bind failed"))
		return p, nil
	}
	if !f.noListen {
		var lc net.ListenConfig
		ln, err := lc.Listen(life, "tcp", net.JoinHostPort(loopback, arg(c.Args, argPort)))
		if err != nil {
			return nil, err
		}
		p.ln = ln
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
	}
	return p, nil
}

func (f *fakeStarter) starts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.commands)
}

func (f *fakeStarter) last() (*fakeProc, Command) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.procs[len(f.procs)-1], f.commands[len(f.commands)-1]
}

func arg(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

type fakeProc struct {
	once sync.Once
	ln   net.Listener
	done chan struct{}
	err  error
}

func (p *fakeProc) exit(err error) {
	p.once.Do(func() {
		if p.ln != nil {
			_ = p.ln.Close()
		}
		p.err = err
		close(p.done)
	})
}

func (p *fakeProc) Done() <-chan struct{} { return p.done }
func (p *fakeProc) Err() error            { return p.err }
func (p *fakeProc) Kill()                 { p.exit(errors.New("killed")) }

type countHandles struct{ open atomic.Int64 }

func (h *countHandles) Handle() func() {
	h.open.Add(1)
	var once sync.Once
	return func() { once.Do(func() { h.open.Add(-1) }) }
}

// freeRange returns a small range of ports that were free a moment ago.
func freeRange(t *testing.T) (int, int) {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", net.JoinHostPort(loopback, "0"))
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	const span = 4
	return port, port + span
}

func options(t *testing.T, f *fakeStarter) Options {
	t.Helper()
	first, last := freeRange(t)
	return Options{
		Binary: "/opt/obscura/obscura", FirstPort: first, LastPort: last,
		StartTimeout: 2 * time.Second, ReadyPoll: 5 * time.Millisecond, IdleTimeout: time.Hour,
		Starter: f, LookPath: func(p string) (string, error) { return p, nil },
	}
}

func TestOneProcessForManyCallers(t *testing.T) {
	f := &fakeStarter{}
	h := &countHandles{}
	opts := options(t, f)
	opts.Handles = h
	m := New(opts)
	defer m.Close()

	const agents = 32
	var wg sync.WaitGroup
	eps := make([]Endpoint, agents)
	for i := range agents {
		wg.Go(func() {
			ep, release, err := m.Acquire(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			eps[i] = ep
		})
	}
	wg.Wait()
	if n := f.starts(); n != 1 {
		t.Fatalf("starts = %d, want 1", n)
	}
	for _, ep := range eps[1:] {
		if ep != eps[0] {
			t.Fatalf("endpoints differ: %+v vs %+v", ep, eps[0])
		}
	}
	if h.open.Load() != 1 {
		t.Fatalf("handles = %d, want 1", h.open.Load())
	}
	m.Close()
	if h.open.Load() != 0 {
		t.Fatalf("handles after close = %d, want 0", h.open.Load())
	}
}

// minTokenLen is the shortest token obscura accepts off loopback.
const minTokenLen = 32

func TestFromConfig(t *testing.T) {
	cfg := config.Defaults().Browser
	o := FromConfig(cfg, "", nil)
	if o.FirstPort != cfg.Ports.First || o.LastPort != cfg.Ports.Last || o.IdleTimeout != cfg.IdleTimeout.Std() || o.Binary != cfg.Obscura {
		t.Fatalf("options = %+v", o)
	}
}

func TestCommandLine(t *testing.T) {
	f := &fakeStarter{}
	opts := options(t, f)
	opts.Stealth = true
	m := New(opts)
	defer m.Close()
	ep, release, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	_, c := f.last()
	if c.Path != opts.Binary {
		t.Errorf("path = %q", c.Path)
	}
	if c.Args[0] != argServe || arg(c.Args, argHost) != loopback || !slices.Contains(c.Args, argStealth) {
		t.Errorf("args = %v", c.Args)
	}
	if slices.Contains(c.Args, argPrivateNet) {
		t.Errorf("private network allowed without config: %v", c.Args)
	}
	if len(c.Env) != 1 || c.Env[0] != tokenEnv+"="+ep.Token || len(ep.Token) < minTokenLen {
		t.Errorf("env = %v, token %q", c.Env, ep.Token)
	}
	if !strings.HasPrefix(ep.URL(), "ws://"+loopback+":") {
		t.Errorf("url = %q", ep.URL())
	}
}

func TestIdleShutdownAndRestart(t *testing.T) {
	f := &fakeStarter{}
	opts := options(t, f)
	opts.IdleTimeout = 10 * time.Millisecond
	m := New(opts)
	defer m.Close()

	first, release, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := f.last()
	release()
	release() // a second release is harmless
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("obscura still running after the idle timeout")
	}
	waitFor(t, func() bool { return !m.Stats().Running })

	second, release, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if second.Generation == first.Generation || f.starts() != 2 {
		t.Fatalf("no restart: %+v then %+v, %d starts", first, second, f.starts())
	}
}

func TestBusyProcessIsNotStoppedForIdleness(t *testing.T) {
	f := &fakeStarter{}
	opts := options(t, f)
	opts.IdleTimeout = 5 * time.Millisecond
	m := New(opts)
	defer m.Close()
	_, r1, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, r2, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r1()
	time.Sleep(20 * time.Millisecond)
	if !m.Stats().Running {
		t.Fatal("stopped while a call held it")
	}
	r2()
}

func TestRestartAfterCrash(t *testing.T) {
	f := &fakeStarter{}
	h := &countHandles{}
	opts := options(t, f)
	opts.Handles = h
	m := New(opts)
	defer m.Close()
	_, release, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	p, _ := f.last()
	p.exit(errors.New("segfault"))
	if m.Stats().Running {
		t.Fatal("crashed process reported running")
	}
	_, release, err = m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if f.starts() != 2 || h.open.Load() != 1 {
		t.Fatalf("starts = %d, handles = %d", f.starts(), h.open.Load())
	}
}

func TestStartFailures(t *testing.T) {
	cases := map[string]struct {
		f    *fakeStarter
		look func(string) (string, error)
		want error
	}{
		"not installed": {
			f:    &fakeStarter{},
			look: func(string) (string, error) { return "", errors.New("not found") },
			want: ErrNotInstalled,
		},
		"cannot exec":     {f: &fakeStarter{err: errors.New("exec format error")}, want: ErrStart},
		"exits at start":  {f: &fakeStarter{exitAtOnce: true}, want: ErrStart},
		"never listening": {f: &fakeStarter{noListen: true}, want: ErrStart},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			opts := options(t, tc.f)
			opts.StartTimeout = 50 * time.Millisecond
			if tc.look != nil {
				opts.LookPath = tc.look
			}
			m := New(opts)
			defer m.Close()
			_, _, err := m.Acquire(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if m.Stats().Running {
				t.Fatal("running after a failed start")
			}
		})
	}
}

func TestLocate(t *testing.T) {
	found := func(p string) (string, error) {
		if p == defaultBinary {
			return "/usr/bin/obscura", nil
		}
		return "", errors.New("not found")
	}
	m := New(Options{LookPath: found})
	defer m.Close()
	if p, err := m.Locate(); err != nil || p != "/usr/bin/obscura" {
		t.Fatalf("PATH lookup = %q, %v", p, err)
	}
	m2 := New(Options{Binary: "/nowhere/obscura", LookPath: found})
	defer m2.Close()
	_, err := m2.Locate()
	if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), "browser.obscura") || !strings.Contains(err.Error(), "wandersim setup") {
		t.Fatalf("configured path error = %v", err)
	}
}

func TestNoFreePort(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", net.JoinHostPort(loopback, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	f := &fakeStarter{}
	opts := options(t, f)
	opts.FirstPort, opts.LastPort = port, port
	m := New(opts)
	defer m.Close()
	if _, _, err := m.Acquire(context.Background()); !errors.Is(err, ErrNoPort) {
		t.Fatalf("err = %v, want ErrNoPort", err)
	}
}

func TestClosed(t *testing.T) {
	f := &fakeStarter{}
	m := New(options(t, f))
	_, release, err := m.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := f.last()
	_ = m.Close()
	release()
	select {
	case <-p.Done():
	default:
		t.Fatal("Close left obscura running")
	}
	if _, _, err := m.Acquire(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}
