// Package executor runs a plan layer by layer. Every step of a layer is a
// short-lived agent queued on the governor's worker pool; each agent turn
// holds a model slot, so a thousand agents cost a bounded number of
// goroutines and concurrent model calls. After its turn a step is
// verified; a failed verification is fed back to the agent and retried
// within the retry budget, and a step that still fails halts its layer:
// the layer's other steps are cancelled and later layers never start.
//
// Progress is published on the bus as it happens (see docs/architecture.md,
// "Swarm events"): LayerChanged for layers, AgentStatusChanged for each
// step agent's lifecycle, and AgentSaid for verification verdicts.
package executor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

// Agent is one step's short-lived agent.
type Agent interface {
	// Work runs one turn on prompt to completion and returns the agent's
	// final answer.
	Work(ctx context.Context, prompt string) (string, error)
	// Close releases the agent; its transcript stays on disk.
	Close()
}

// Spawner creates a step's agent under the given ID, working in dir:
// its own checkout, the run's, or the shared workspace when empty.
type Spawner interface {
	Spawn(ctx context.Context, id domain.AgentID, step plan.Step, dir string) (Agent, error)
}

// Verifier checks a step's work.
type Verifier interface {
	Verify(ctx context.Context, t verify.Target) (verify.Report, error)
}

// Pool runs tasks on the governor's bounded workers.
type Pool interface {
	Submit(ctx context.Context, t governor.Task) error
}

// Slots is the slice of the governor an agent turn needs.
type Slots interface {
	Acquire(ctx context.Context, c governor.Class, n int64) (governor.Release, error)
}

// ChangeLog reports the paths an agent wrote, and forgets an agent once
// its step is over.
type ChangeLog interface {
	Changed(agent domain.AgentID) []string
	Forget(agent domain.AgentID)
}

// Publisher receives swarm events.
type Publisher interface{ Publish(e domain.Event) int }

// Options wire an executor.
type Options struct {
	Spawner  Spawner
	Verifier Verifier
	Pool     Pool
	Slots    Slots
	Changes  ChangeLog
	// Leases, when set, tracks every step agent's liveness.
	Leases Leases
	// Workspaces, when set, gives every run a checkout of its own and
	// every step in Writers one off it (config swarm.worktrees).
	Workspaces Workspaces
	Writers    []plan.Category
	Events     Publisher
	Clock      ports.Clock
	IDs        ports.IDSource
	Text       Text
	// Session is the session the swarm runs for; events carry it.
	Session domain.SessionID
	// Run names the run; events carry it in Meta.Run and agent IDs
	// start with it. Empty mints one from IDs.
	Run domain.RunID
	// Label is the run's label, for its commits; empty uses Run.
	Label string
	// SubjectRunes caps the brief in a step commit's subject (config
	// swarm.commit_subject); 0 keeps it whole.
	SubjectRunes int
	// RetryBudget is how many times a step retries after failing
	// verification (config swarm.retry_budget).
	RetryBudget int
	// MaxAlive caps step agents running at once (config
	// swarm.max_agents); zero leaves it to the governor.
	MaxAlive int
}

// TextFile holds the executor's prompts and verdict copy, relative to
// the asset root.
const TextFile = "executor.json"

// Text is what the executor tells agents and shows as verdicts.
type Text struct {
	// Step frames a step for its agent: %s is the task, then the step's
	// category, then its brief.
	Step string `json:"step"`
	// Retry asks an agent to fix its work: %s is the failed checks.
	Retry string `json:"retry"`
	// Verified is the verdict an agent hears when its checks pass.
	Verified string `json:"verified"`
	// Halted notes a step stopped because its layer failed.
	Halted string `json:"halted"`
	// Commit formats the commits a step's work is merged back with.
	Commit CommitText `json:"commit"`
	// Conflict is the verdict when merging back fails: %v is why.
	Conflict string `json:"conflict"`
}

// ErrText is returned when the executor's copy is incomplete.
var ErrText = fmt.Errorf("executor: %s needs step, retry, verified, halted, every commit format and conflict", TextFile)

// LoadText reads the executor's copy.
func LoadText(fsys fs.FS) (Text, error) {
	var t Text
	if err := assets.Decode(fsys, TextFile, &t); err != nil {
		return Text{}, fmt.Errorf("executor: %w", err)
	}
	if t.Step == "" || t.Retry == "" || t.Verified == "" || t.Halted == "" || !t.Commit.complete() || t.Conflict == "" {
		return Text{}, ErrText
	}
	return t, nil
}

// Errors.
var (
	// ErrLayerFailed is returned when a step exhausts its retries.
	ErrLayerFailed = errors.New("executor: layer failed verification")
	// ErrVerification is a step's error when its last attempt failed
	// verification.
	ErrVerification = errors.New("verification failed")
)

// StepResult is how one step ended.
type StepResult struct {
	Step  plan.Step
	Agent domain.AgentID
	// Attempts counts turns, the first included.
	Attempts int
	Answer   string
	Report   verify.Report
	Err      error
	// Usage and Cost are what the step's agent spent, when it knows
	// (Spender).
	Usage domain.Usage
	Cost  domain.Micros
}

// LayerResult is how one layer ended, its steps in plan order.
type LayerResult struct {
	Layer domain.LayerID
	Steps []StepResult
}

// Failed lists the steps that did not pass.
func (l LayerResult) Failed() []StepResult {
	var out []StepResult
	for _, s := range l.Steps {
		if s.Err != nil {
			out = append(out, s)
		}
	}
	return out
}

// Result is every layer that ran, and where their work is.
type Result struct {
	Layers []LayerResult
	// Work is the run's branch; zero when the run shared the workspace.
	Work Work
}

// Executor runs plans: one run each, since its events carry the run.
type Executor struct {
	o Options
}

// New returns an executor.
func New(o Options) *Executor { return &Executor{o: o} }

// agentSeparator joins a run's ID and a step's ID into the agent's ID.
const agentSeparator = "/"

// agentID names the agent running step in run.
func agentID(run string, step domain.StepID) domain.AgentID {
	return domain.NewID[domain.AgentID](run + agentSeparator + string(step))
}

// StepOf returns the step a step agent's ID names, and false for an
// agent that is not a step agent.
func StepOf(agent domain.AgentID) (domain.StepID, bool) {
	_, step, ok := strings.Cut(string(agent), agentSeparator)
	return domain.StepID(step), ok
}

// RunOf returns the run a step agent's ID names, and false for an
// agent that is not a step agent.
func RunOf(agent domain.AgentID) (domain.RunID, bool) {
	run, _, ok := strings.Cut(string(agent), agentSeparator)
	return domain.RunID(run), ok
}

// Progress describes p with every step idle and its agent assigned:
// the layout PlanReady carries.
func Progress(p plan.Plan, run string) []domain.LayerProgress {
	out := make([]domain.LayerProgress, len(p.Layers))
	for i, l := range p.Layers {
		lp := domain.LayerProgress{Layer: l.ID, Total: len(l.Steps), Steps: make([]domain.StepProgress, len(l.Steps))}
		for j, s := range l.Steps {
			lp.Steps[j] = domain.StepProgress{
				Step: s.ID, Agent: agentID(run, s.ID), Category: s.Category.String(), Brief: s.Brief,
			}
		}
		out[i] = lp
	}
	return out
}

// Run executes p layer by layer and returns what ran. It stops at the
// first layer that fails (ErrLayerFailed) or when ctx ends (ctx's
// error); in both cases no step work is left running when it returns.
// With Workspaces, each layer builds on the work earlier layers merged
// into the run's checkout, which Run closes before it returns.
func (e *Executor) Run(ctx context.Context, p plan.Plan) (res Result, err error) {
	if e.o.Run == "" {
		// Each run of an unnamed executor gets its own ID.
		o := e.o
		o.Run = domain.RunID(e.o.IDs.NewID())
		return (&Executor{o: o}).Run(ctx, p)
	}
	run := string(e.o.Run)
	rs, err := e.openSpace(ctx, run)
	if err != nil {
		return res, err
	}
	if rs != nil {
		defer func() {
			work, cerr := rs.Close(context.WithoutCancel(ctx))
			res.Work = work
			if cerr != nil && err == nil {
				err = fmt.Errorf("executor: workspace: %w", cerr)
			}
		}()
	}
	e.publish(domain.PlanReady{Meta: e.meta(""), Task: p.Task, Layers: Progress(p, run)})
	for _, l := range p.Layers {
		lr, err := e.layer(ctx, rs, run, p.Task, l)
		res.Layers = append(res.Layers, lr)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// layerRun is the shared state of one running layer.
type layerRun struct {
	e     *Executor
	task  string
	layer domain.LayerID
	total int
	// rs is the run's space; nil when the run shares the workspace.
	rs RunSpace
	// done counts finished steps, for the LayerChanged a joining agent
	// publishes.
	done atomic.Int64

	mu        sync.Mutex
	abandoned bool
	working   sync.WaitGroup
}

// layer runs l's steps in parallel and waits for them all.
func (e *Executor) layer(parent context.Context, rs RunSpace, run, task string, l plan.Layer) (LayerResult, error) {
	ctx, halt := context.WithCancel(parent)
	defer halt()
	total := len(l.Steps)
	lr := &layerRun{e: e, task: task, layer: l.ID, total: total, rs: rs}
	out := LayerResult{Layer: l.ID, Steps: make([]StepResult, len(l.Steps))}
	e.publishLayer(l.ID, domain.AgentWorking, 0, total)

	// Buffered for every step, so a step never blocks on reporting.
	results := make(chan indexed, total)
	alive := lr.limiter()
	submitted := 0
	var failed error
	for i, s := range l.Steps {
		id := agentID(run, s.ID)
		out.Steps[i] = StepResult{Step: s, Agent: id, Err: ErrHalted}
		if err := lr.submit(ctx, alive, results, i, id, s); err != nil {
			if ctx.Err() == nil {
				out.Steps[i].Err, failed = err, err
			}
			break
		}
		submitted++
	}

	finished := 0
	collect := func(d indexed) {
		finished++
		lr.done.Store(int64(finished))
		out.Steps[d.i] = d.r
		if d.r.Err != nil && failed == nil && !errors.Is(d.r.Err, ErrHalted) {
			failed = d.r.Err
			halt()
		}
		e.publishLayer(l.ID, domain.AgentWorking, finished, total)
	}
	for finished < submitted && failed == nil && ctx.Err() == nil {
		select {
		case d := <-results:
			collect(d)
		case <-ctx.Done():
		}
	}
	// Stop steps that have not started and wait for running ones, so
	// nothing of the layer outlives this call.
	halt()
	lr.abandon()
	for drained := false; !drained; {
		select {
		case d := <-results:
			collect(d)
		default:
			drained = true
		}
	}
	switch {
	case parent.Err() != nil:
		e.publishLayer(l.ID, domain.AgentFailed, finished, total)
		return out, context.Cause(parent)
	case failed != nil:
		e.publishLayer(l.ID, domain.AgentFailed, finished, total)
		return out, fmt.Errorf("%w: %s: %w", ErrLayerFailed, l.ID, failed)
	}
	e.publishLayer(l.ID, domain.AgentDone, total, total)
	return out, nil
}

// indexed is a step's result and its place in the layer.
type indexed struct {
	i int
	r StepResult
}

// limiter returns a semaphore of MaxAlive slots, or nil for no cap.
func (lr *layerRun) limiter() chan struct{} {
	if lr.e.o.MaxAlive <= 0 {
		return nil
	}
	return make(chan struct{}, lr.e.o.MaxAlive)
}

// submit queues step s on the pool once MaxAlive allows.
func (lr *layerRun) submit(ctx context.Context, alive chan struct{}, results chan<- indexed, i int, id domain.AgentID, s plan.Step) error {
	if alive != nil {
		select {
		case alive <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	err := lr.e.o.Pool.Submit(ctx, func(poolCtx context.Context) {
		if alive != nil {
			defer func() { <-alive }()
		}
		if !lr.start() {
			results <- indexed{i, StepResult{Step: s, Agent: id, Err: ErrHalted}}
			return
		}
		defer lr.working.Done()
		results <- indexed{i, lr.step(ctx, poolCtx, id, s)}
	})
	if err != nil && alive != nil {
		<-alive
	}
	return err
}

// abandon stops new steps from starting and waits for running ones.
func (lr *layerRun) abandon() {
	lr.mu.Lock()
	lr.abandoned = true
	lr.mu.Unlock()
	lr.working.Wait()
}

// start registers a step as running, unless the layer was abandoned.
func (lr *layerRun) start() bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.abandoned {
		return false
	}
	lr.working.Add(1)
	return true
}

func (e *Executor) meta(agent domain.AgentID) domain.Meta {
	return domain.Meta{At: e.o.Clock.Now(), Session: e.o.Session, Agent: agent, Run: e.o.Run}
}

func (e *Executor) publish(ev domain.Event) {
	if e.o.Events != nil {
		e.o.Events.Publish(ev)
	}
}

func (e *Executor) publishLayer(id domain.LayerID, s domain.AgentStatus, done, total int) {
	e.publish(domain.LayerChanged{Meta: e.meta(""), Layer: id, Status: s, Done: done, Total: total})
}

func (e *Executor) status(agent domain.AgentID, s domain.AgentStatus, note string) {
	e.publish(domain.AgentStatusChanged{Meta: e.meta(agent), Status: s, Note: note})
}
