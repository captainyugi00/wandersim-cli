// Package procs registers every command our agents start, so the shell
// can show what runs, what has gone quiet and what has run long, and
// stop one on request. It knows only the commands registered with it:
// it can never stop a process the agents did not start.
package procs

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Errors.
var (
	// ErrUnknown is a process the registry does not know: never started
	// by our agents, or forgotten since it ended.
	ErrUnknown = errors.New("procs: unknown process")
	// ErrEnded is a process that has already exited.
	ErrEnded = errors.New("procs: process already ended")
)

// Options bound the registry.
type Options struct {
	// MaxFinished caps the ended processes kept; the oldest go first.
	// Running ones are always kept.
	MaxFinished int
	// MaxCommand caps a command line, in runes.
	MaxCommand int
	// Tail caps the output kept per process, in bytes; the newest stays.
	Tail int
	// LongAfter marks a process running longer as long-running;
	// StaleAfter marks one silent longer (no output, no beat) as stale.
	LongAfter  time.Duration
	StaleAfter time.Duration
	// Mask hides secrets in a command line; nil keeps it as it is.
	Mask func(string) string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// OptionsFrom builds options from the processes config section.
func OptionsFrom(c config.Processes) Options {
	return Options{
		MaxFinished: c.MaxFinished, MaxCommand: c.MaxCommand, Tail: int(c.Tail),
		LongAfter: c.LongAfter.Std(), StaleAfter: c.StaleAfter.Std(),
	}
}

// Process is a snapshot of one command.
type Process struct {
	ID    domain.ProcessID
	Agent domain.AgentID
	// Call is the tool call that started it, when one did, so a view
	// can find the call's output in the transcript.
	Call domain.ToolCallID
	// Command is the command line, masked and cut to MaxCommand.
	Command string
	Dir     string
	State   domain.ProcessState
	// Exit is the exit status once it ended; -1 when there is none.
	Exit int
	// Started, Ended and Heard are when it started, ended, and last
	// wrote output or beat.
	Started, Ended, Heard time.Time
	// Long and Stale are as of the snapshot: running past LongAfter, and
	// silent past StaleAfter.
	Long, Stale bool
	// Tail is the newest output, at most Tail bytes.
	Tail string
}

// Elapsed is how long the process ran, or has run so far.
func (p Process) Elapsed(now time.Time) time.Duration {
	if p.State.Ended() {
		return p.Ended.Sub(p.Started)
	}
	return now.Sub(p.Started)
}

type proc struct {
	Process
	tail    []byte
	kill    func()
	killing bool
}

// Registry is every registered command. It starts no goroutines and is
// safe for concurrent use.
type Registry struct {
	o       Options
	changed chan struct{}

	mu      sync.Mutex
	procs   map[domain.ProcessID]*proc
	order   []domain.ProcessID
	next    uint64
	version uint64
}

// New returns an empty registry.
func New(o Options) *Registry {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Registry{o: o, changed: make(chan struct{}, 1), procs: map[domain.ProcessID]*proc{}}
}

// Changed is signalled after a process starts, ends or is forgotten.
func (r *Registry) Changed() <-chan struct{} { return r.changed }

// Version grows with every start, end and kill.
func (r *Registry) Version() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

// signal records a change; the caller holds mu.
func (r *Registry) signal() {
	r.version++
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// Start registers a command agent starts in dir. kill stops it (cancels
// its context); it is the only way the registry stops anything.
func (r *Registry) Start(agent domain.AgentID, command, dir string, kill func()) *Handle {
	return r.StartCall(agent, "", command, dir, kill)
}

// StartCall is Start for a command the tool call call runs.
func (r *Registry) StartCall(agent domain.AgentID, call domain.ToolCallID, command, dir string, kill func()) *Handle {
	if r.o.Mask != nil {
		command = r.o.Mask(command)
	}
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	id := domain.ProcessID(strconv.FormatUint(r.next, 10))
	r.procs[id] = &proc{
		Process: Process{
			ID: id, Agent: agent, Call: call, Command: cut(command, r.o.MaxCommand), Dir: dir,
			State: domain.ProcessRunning, Exit: -1, Started: now, Heard: now,
		},
		kill: kill,
	}
	r.order = append(r.order, id)
	r.signal()
	return &Handle{r: r, id: id}
}

// cut keeps the first n runes of s, marking the cut.
func cut(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Kill stops a running process the agents started.
func (r *Registry) Kill(id domain.ProcessID) error {
	r.mu.Lock()
	p, ok := r.procs[id]
	if !ok {
		r.mu.Unlock()
		return ErrUnknown
	}
	if p.State.Ended() {
		r.mu.Unlock()
		return ErrEnded
	}
	p.killing = true
	kill := p.kill
	r.signal()
	r.mu.Unlock()
	if kill != nil {
		kill()
	}
	return nil
}

// List returns every process, oldest first, as of now.
func (r *Registry) List() []Process {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Process, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.snapshot(r.procs[id], now))
	}
	return out
}

// Get returns one process as of now.
func (r *Registry) Get(id domain.ProcessID) (Process, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	if !ok {
		return Process{}, false
	}
	return r.snapshot(p, r.o.Now()), true
}

// Running counts the processes still running.
func (r *Registry) Running() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.procs {
		if !p.State.Ended() {
			n++
		}
	}
	return n
}

// snapshot copies p with its flags as of now; the caller holds mu.
func (r *Registry) snapshot(p *proc, now time.Time) Process {
	out := p.Process
	out.Tail = string(p.tail)
	if !out.State.Ended() {
		out.Long = r.o.LongAfter > 0 && now.Sub(out.Started) >= r.o.LongAfter
		out.Stale = r.o.StaleAfter > 0 && now.Sub(out.Heard) >= r.o.StaleAfter
	}
	return out
}

// evict forgets the oldest ended processes past MaxFinished; the caller
// holds mu.
func (r *Registry) evict() {
	ended := 0
	for _, id := range r.order {
		if r.procs[id].State.Ended() {
			ended++
		}
	}
	for over := ended - max(0, r.o.MaxFinished); over > 0; over-- {
		i := slices.IndexFunc(r.order, func(id domain.ProcessID) bool { return r.procs[id].State.Ended() })
		delete(r.procs, r.order[i])
		r.order = slices.Delete(r.order, i, i+1)
	}
}

// Handle is one registered process, held by whoever runs it.
type Handle struct {
	r  *Registry
	id domain.ProcessID
}

// ID is the process's ID.
func (h *Handle) ID() domain.ProcessID { return h.id }

// Write records output: it keeps the newest Tail bytes and counts as a
// heartbeat. It never fails, so it can sit beside the real output.
func (h *Handle) Write(b []byte) (int, error) {
	now := h.r.o.Now()
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	p, ok := h.r.procs[h.id]
	if !ok {
		return len(b), nil
	}
	p.Heard = now
	p.tail = append(p.tail, b...)
	if over := len(p.tail) - h.r.o.Tail; over > 0 {
		p.tail = append(p.tail[:0], p.tail[over:]...)
	}
	return len(b), nil
}

// Beat records that the process is alive without output.
func (h *Handle) Beat() {
	now := h.r.o.Now()
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	if p, ok := h.r.procs[h.id]; ok {
		p.Heard = now
	}
}

// Finish records the end: exit is the exit status (-1 when it never
// ran or has none). A process stopped through Kill, or whose context
// ended (stopped is true), ends killed; otherwise status 0 is done and
// anything else failed.
func (h *Handle) Finish(exit int, stopped bool) {
	now := h.r.o.Now()
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	p, ok := h.r.procs[h.id]
	if !ok || p.State.Ended() {
		return
	}
	p.Ended, p.Exit, p.kill = now, exit, nil
	switch {
	case p.killing || stopped:
		p.State = domain.ProcessKilled
	case exit == 0:
		p.State = domain.ProcessDone
	default:
		p.State = domain.ProcessFailed
	}
	h.r.evict()
	h.r.signal()
}
