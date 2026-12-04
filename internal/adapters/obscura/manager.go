// Package obscura runs the one shared obscura browser process
// (docs/adr/0005). The process starts on the first acquire, serves CDP on
// a free loopback port from the configured range, exits after an idle
// timeout, restarts on the next acquire if it crashed, and is killed on
// Close. The binary is found at the configured path, else on PATH, else
// where `wandersim setup` installed the pinned release (install.go); a
// missing binary is a typed error with install guidance. Nothing is
// downloaded at call time.
package obscura

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// Command-line facts of `obscura serve`.
const (
	defaultBinary   = "obscura"
	loopback        = "127.0.0.1"
	tokenEnv        = "OBSCURA_CDP_TOKEN" //nolint:gosec // the variable name, not a credential
	argServe        = "serve"
	argHost         = "--host"
	argPort         = "--port"
	argQuiet        = "--quiet"
	argStealth      = "--stealth"
	argPrivateNet   = "--allow-private-network"
	argVersion      = "--version"
	installGuidance = "run `wandersim setup` to install the pinned obscura release, " +
		"or put obscura on PATH, or set browser.obscura to its path"
)

// Errors.
var (
	// ErrNotInstalled means no obscura binary was found.
	ErrNotInstalled = errors.New("obscura is not installed")
	// ErrNoPort means every port in the configured range is taken.
	ErrNoPort = errors.New("obscura: no free port in browser.ports")
	// ErrStart means obscura did not come up.
	ErrStart = errors.New("obscura did not start")
	// ErrClosed means the manager was closed.
	ErrClosed = errors.New("obscura: manager closed")
)

// Command is a process to start.
type Command struct {
	Path string
	Args []string
	// Env is extra environment, KEY=VALUE, on top of the CLI's own.
	Env []string
}

// Process is a started process.
type Process interface {
	// Done is closed once the process has exited.
	Done() <-chan struct{}
	// Err is why it exited, with the tail of its stderr; valid after Done.
	Err() error
	// Kill ends it at once.
	Kill()
}

// Starter starts processes. Tests substitute a fake.
type Starter interface {
	Start(life context.Context, c Command) (Process, error)
}

// Handles counts open handles (the meter in production).
type Handles interface{ Handle() func() }

// Options configures the manager.
type Options struct {
	// Binary is the configured path; empty searches PATH.
	Binary string
	// Installed is where setup installs the pinned release; it is used
	// when neither Binary nor PATH has obscura and it exists.
	Installed string
	// FirstPort and LastPort bound the ports obscura may listen on.
	FirstPort, LastPort int
	Stealth             bool
	AllowPrivateNetwork bool
	StartTimeout        time.Duration
	ReadyPoll           time.Duration
	IdleTimeout         time.Duration
	// Starter defaults to running real processes.
	Starter Starter
	// LookPath defaults to exec.LookPath.
	LookPath func(file string) (string, error)
	Handles  Handles
}

// FromConfig builds options from the browser config section;
// installed is the release setup installs, or "" when none can be.
func FromConfig(cfg config.Browser, installed string, handles Handles) Options {
	return Options{
		Binary: cfg.Obscura, Installed: installed, FirstPort: cfg.Ports.First, LastPort: cfg.Ports.Last,
		Stealth: cfg.Stealth, AllowPrivateNetwork: cfg.AllowPrivateNetwork,
		StartTimeout: cfg.StartTimeout.Std(), ReadyPoll: cfg.ReadyPoll.Std(), IdleTimeout: cfg.IdleTimeout.Std(),
		Handles: handles,
	}
}

// Endpoint is where a running obscura serves CDP.
type Endpoint struct {
	// Addr is host:port on loopback.
	Addr string
	// Token is the bearer token the process was started with.
	Token string
	// Generation changes every time a new process starts, so clients
	// know to reconnect.
	Generation uint64
}

// URL is the browser-level CDP WebSocket URL.
func (e Endpoint) URL() string { return "ws://" + e.Addr + "/devtools/browser" }

// Manager owns the shared obscura process.
type Manager struct {
	opts   Options
	life   context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	proc     *running
	inFlight int
	idle     *time.Timer
	closed   bool
	starts   uint64
	nextPort int
}

type running struct {
	p      Process
	ep     Endpoint
	handle func()
}

// New returns a manager; nothing starts until the first Acquire.
func New(opts Options) *Manager {
	if opts.Starter == nil {
		opts.Starter = execStarter{}
	}
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	life, cancel := context.WithCancel(context.Background())
	return &Manager{opts: opts, life: life, cancel: cancel, nextPort: opts.FirstPort}
}

// Acquire returns the endpoint of a running obscura, starting one if
// none runs. Call release when the browser call is done; the idle timer
// starts once no call holds the process.
func (m *Manager) Acquire(ctx context.Context) (Endpoint, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Endpoint{}, nil, ErrClosed
	}
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	if m.proc != nil {
		select {
		case <-m.proc.p.Done():
			m.proc.handle()
			m.proc = nil
		default:
		}
	}
	if m.proc == nil {
		r, err := m.start(ctx)
		if err != nil {
			return Endpoint{}, nil, err
		}
		m.proc = r
	}
	m.inFlight++
	r := m.proc
	var once sync.Once
	return r.ep, func() { once.Do(func() { m.release(r) }) }, nil
}

// Locate returns the obscura binary: the configured path, else PATH,
// else the installed release. It only looks at the file system.
func (m *Manager) Locate() (string, error) { return Locate(m.opts) }

// Locate finds the binary opts name: browser.obscura, else obscura on
// PATH, else the release setup installed.
func Locate(opts Options) (string, error) {
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if opts.Binary != "" {
		path, err := look(opts.Binary)
		if err != nil {
			return "", fmt.Errorf("%w at browser.obscura %q: %v; %s", ErrNotInstalled, opts.Binary, err, installGuidance) //nolint:errorlint // the lookup error is detail
		}
		return path, nil
	}
	if path, err := look(defaultBinary); err == nil {
		return path, nil
	}
	if opts.Installed != "" {
		if st, err := os.Stat(opts.Installed); err == nil && st.Mode().IsRegular() {
			return opts.Installed, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrNotInstalled, installGuidance)
}

// Version runs `obscura --version` and returns what it prints, such as
// "obscura 0.2.8", trimmed.
func Version(ctx context.Context, path string) (string, error) {
	out, err := exec.CommandContext(ctx, path, argVersion).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// start runs a new process and waits for its endpoint. Called with mu
// held, so concurrent acquires share one process.
func (m *Manager) start(ctx context.Context) (*running, error) {
	path, err := m.Locate()
	if err != nil {
		return nil, err
	}
	port, err := m.freePort()
	if err != nil {
		return nil, err
	}
	token := rand.Text() + rand.Text()
	addr := net.JoinHostPort(loopback, strconv.Itoa(port))
	args := []string{argServe, argHost, loopback, argPort, strconv.Itoa(port), argQuiet}
	if m.opts.Stealth {
		args = append(args, argStealth)
	}
	if m.opts.AllowPrivateNetwork {
		args = append(args, argPrivateNet)
	}
	p, err := m.opts.Starter.Start(m.life, Command{Path: path, Args: args, Env: []string{tokenEnv + "=" + token}}) //nolint:contextcheck // the process outlives the call that starts it
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStart, err) //nolint:errorlint // detail
	}
	if err := m.waitReady(ctx, p, addr); err != nil {
		p.Kill()
		<-p.Done()
		return nil, err
	}
	m.starts++
	handle := func() {}
	if m.opts.Handles != nil {
		handle = m.opts.Handles.Handle()
	}
	return &running{p: p, ep: Endpoint{Addr: addr, Token: token, Generation: m.starts}, handle: handle}, nil
}

// waitReady polls the port until obscura accepts connections, the
// process exits, the start timeout passes or ctx ends.
func (m *Manager) waitReady(ctx context.Context, p Process, addr string) error {
	deadline := time.NewTimer(m.opts.StartTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(m.opts.ReadyPoll)
	defer poll.Stop()
	var d net.Dialer
	for {
		dctx, cancel := context.WithTimeout(ctx, m.opts.ReadyPoll)
		c, err := d.DialContext(dctx, "tcp", addr)
		cancel()
		if err == nil {
			_ = c.Close()
			return nil
		}
		select {
		case <-p.Done():
			return fmt.Errorf("%w: %v", ErrStart, p.Err()) //nolint:errorlint // detail
		case <-deadline.C:
			return fmt.Errorf("%w: no CDP endpoint on %s within %s", ErrStart, addr, m.opts.StartTimeout)
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		}
	}
}

// freePort returns the next port in range that accepts a listener,
// starting after the last one used so a restart avoids a port in
// TIME_WAIT.
func (m *Manager) freePort() (int, error) {
	span := m.opts.LastPort - m.opts.FirstPort + 1
	for i := range span {
		port := m.opts.FirstPort + (m.nextPort-m.opts.FirstPort+i)%span
		var lc net.ListenConfig
		ln, err := lc.Listen(m.life, "tcp", net.JoinHostPort(loopback, strconv.Itoa(port)))
		if err != nil {
			continue
		}
		_ = ln.Close()
		m.nextPort = port + 1
		return port, nil
	}
	return 0, ErrNoPort
}

func (m *Manager) release(r *running) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inFlight--
	if m.inFlight > 0 || m.closed || m.proc != r {
		return
	}
	m.idle = time.AfterFunc(m.opts.IdleTimeout, func() { m.stopIdle(r) })
}

func (m *Manager) stopIdle(r *running) {
	m.mu.Lock()
	if m.proc != r || m.inFlight > 0 {
		m.mu.Unlock()
		return
	}
	m.proc, m.idle = nil, nil
	m.mu.Unlock()
	r.stop()
}

func (r *running) stop() {
	r.p.Kill()
	<-r.p.Done()
	r.handle()
}

// Close kills the process; later acquires fail.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	r := m.proc
	m.proc = nil
	m.mu.Unlock()
	if r != nil {
		r.stop()
	}
	m.cancel()
	return nil
}

// Stats is a point-in-time view of the manager.
type Stats struct {
	Running  bool
	InFlight int
	Starts   uint64
}

// Stats reports whether obscura runs, open calls and lifetime starts.
func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	running := false
	if m.proc != nil {
		select {
		case <-m.proc.p.Done():
		default:
			running = true
		}
	}
	return Stats{Running: running, InFlight: m.inFlight, Starts: m.starts}
}
