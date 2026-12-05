// Package runs lets a session run several swarms at once. Every run
// gets a typed ID, a short label derived from its prompt and a status
// (planning, running, verifying, done, failed, cancelled), published on
// the bus as RunChanged. At most Max runs are live at a time; past that
// Start fails with ErrLimit instead of queueing, so the user sees why.
//
// A run lives under the manager, not under the turn that started it: a
// turn may let go of its run (the shell's "background" key) and the run
// keeps going until it ends, is cancelled, or the manager closes.
package runs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Publisher receives events.
type Publisher interface{ Publish(e domain.Event) int }

// Func runs one swarm as run, publishing its events to events. It
// returns the run's one-line summary.
type Func func(ctx context.Context, run domain.RunID, events Publisher) (summary string, err error)

// Options wire a manager.
type Options struct {
	// Max caps runs live at once (config swarm.max_runs).
	Max int
	// Events is where runs publish: the bus.
	Events Publisher
	Clock  ports.Clock
	IDs    ports.IDSource
	Labels Labels
}

// Errors.
var (
	// ErrLimit is returned by Start while Max runs are live.
	ErrLimit = errors.New("too many swarms are running")
	// ErrClosed is returned by Start after Close.
	ErrClosed = errors.New("runs: closed")
	// ErrCancelled is a run's cause when the user cancelled it.
	ErrCancelled = domain.CancelCause("swarm cancelled")
)

// Manager owns the session's runs. It is safe for concurrent use.
type Manager struct {
	o  Options
	wg sync.WaitGroup

	mu     sync.Mutex
	live   []*Run
	closed bool
}

// New returns a manager with no runs.
func New(o Options) *Manager {
	o.Max = max(1, o.Max)
	return &Manager{o: o}
}

// Max is how many runs may be live at once.
func (m *Manager) Max() int { return m.o.Max }

// Live returns the runs that have not ended, oldest first.
func (m *Manager) Live() []*Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.live)
}

// Get returns the live run id.
func (m *Manager) Get(id domain.RunID) (*Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.live, func(r *Run) bool { return r.ID == id })
	if i < 0 {
		return nil, false
	}
	return m.live[i], true
}

// Start runs fn as a new run of task for session, unless Max runs are
// live (ErrLimit). progress, when set, receives the run's events too.
// The run does not end with ctx: only Cancel, its own end, or Close
// stop it. ctx's values are kept.
func (m *Manager) Start(ctx context.Context, session domain.SessionID, task string, progress Publisher, fn Func) (*Run, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if len(m.live) >= m.o.Max {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w (%d of swarm.max_runs %d)", ErrLimit, len(m.live), m.o.Max)
	}
	label := m.o.Labels.unique(m.o.Labels.Label(task), func(l string) bool {
		return slices.ContainsFunc(m.live, func(r *Run) bool { return r.Label == l })
	})
	runCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	r := &Run{
		ID: domain.RunID(m.o.IDs.NewID()), Label: label, Task: task, Session: session, Started: m.o.Clock.Now(),
		m: m, cancel: cancel, done: make(chan struct{}), agents: map[domain.AgentID]domain.AgentStatus{},
	}
	r.out = fanout{m.o.Events}
	if progress != nil {
		r.out = append(r.out, progress)
	}
	m.live = append(m.live, r)
	m.wg.Add(1)
	m.mu.Unlock()

	r.announce(domain.RunPlanning, "")
	go func() {
		defer m.wg.Done()
		defer cancel(nil)
		summary, err := fn(runCtx, r.ID, r)
		r.end(runCtx, summary, err)
	}()
	return r, nil
}

// Close cancels every live run and waits for them to end.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	live := slices.Clone(m.live)
	m.mu.Unlock()
	for _, r := range live {
		r.cancel(domain.ErrShutdown)
	}
	m.wg.Wait()
}

func (m *Manager) forget(r *Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.live = slices.DeleteFunc(m.live, func(x *Run) bool { return x == r })
}

// Run is one swarm run.
type Run struct {
	ID      domain.RunID
	Label   string
	Task    string
	Session domain.SessionID
	Started time.Time

	m      *Manager
	out    fanout
	cancel context.CancelCauseFunc
	done   chan struct{}

	mu      sync.Mutex
	status  domain.RunStatus
	agents  map[domain.AgentID]domain.AgentStatus
	summary string
	err     error
}

// Done is closed when the run has ended and published its last status.
func (r *Run) Done() <-chan struct{} { return r.done }

// Cancel stops the run; Done closes once nothing of it runs.
func (r *Run) Cancel() { r.cancel(ErrCancelled) }

// CancelWith stops the run for cause, which its report and agents
// carry instead of a bare "context canceled"; nil means ErrCancelled.
func (r *Run) CancelWith(cause error) {
	if cause == nil {
		cause = ErrCancelled
	}
	r.cancel(cause)
}

// Status is where the run stands.
func (r *Run) Status() domain.RunStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Result is the run's summary and error, once Done is closed.
func (r *Run) Result() (string, error) {
	<-r.done
	return r.summary, r.err
}

// Publish implements Publisher for the run's Func: it follows the
// run's phase from its events and forwards them.
func (r *Run) Publish(e domain.Event) int {
	if next, moved := r.follow(e); moved {
		defer r.announce(next, "")
	}
	return r.out.Publish(e)
}

// follow folds e into the run's phase: running once the plan is out,
// verifying while every active agent runs its checks.
func (r *Run) follow(e domain.Event) (domain.RunStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.Terminal() {
		return r.status, false
	}
	switch e := e.(type) {
	case domain.PlanReady:
	case domain.AgentStatusChanged:
		r.agents[e.Agent] = e.Status
	default:
		return r.status, false
	}
	next := domain.RunRunning
	verifying, active := 0, 0
	for _, s := range r.agents {
		if s.Terminal() {
			continue
		}
		active++
		if s == domain.AgentVerifying {
			verifying++
		}
	}
	if active > 0 && verifying == active {
		next = domain.RunVerifying
	}
	if next == r.status {
		return next, false
	}
	r.status = next
	return next, true
}

// end records how the run ended and announces it.
func (r *Run) end(ctx context.Context, summary string, err error) {
	status := domain.RunDone
	switch {
	case err != nil && ctx.Err() != nil:
		status = domain.RunCancelled
	case errors.Is(err, domain.ErrPartial):
		status = domain.RunPartial
	case err != nil:
		status = domain.RunFailed
	}
	if status == domain.RunCancelled {
		// Say why: the user, the turn, or the shell closing.
		err = context.Cause(ctx)
	}
	note := summary
	if note == "" && err != nil {
		note = err.Error()
	}
	r.mu.Lock()
	r.status, r.summary, r.err = status, summary, err
	r.mu.Unlock()
	r.m.forget(r)
	r.announce(status, note)
	close(r.done)
}

func (r *Run) announce(s domain.RunStatus, note string) {
	r.mu.Lock()
	if !s.Terminal() {
		r.status = s
	}
	r.mu.Unlock()
	r.out.Publish(domain.RunChanged{
		Meta:  domain.Meta{At: r.m.o.Clock.Now(), Session: r.Session, Run: r.ID},
		Label: r.Label, Task: r.Task, Status: s, Note: note,
	})
}

// fanout publishes each event to every publisher.
type fanout []Publisher

func (f fanout) Publish(e domain.Event) int {
	n := 0
	for _, p := range f {
		if p != nil {
			n += p.Publish(e)
		}
	}
	return n
}
