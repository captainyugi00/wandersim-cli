// Package router runs the shell's turns and the swarms the model asks
// for. Every prompt goes to the main agent; no keyword routes it. The
// agent decides when a task pays for other agents and calls the swarm
// or agent tool, which land in Spawn: the task is planned (or, for one
// sub-agent, made a one-step plan), put to the user when
// swarm.ask_first is set, and run layer by layer under the run manager.
// The main agent's runs go on beside the conversation: the tool
// returns once the run has started, and when the run ends its report is
// held for the main agent's next turn (Pending, Reports, Wake) and
// posted to its mailbox then; wait_run waits for one on purpose. A step
// agent allowed to spawn follows its run, and the tool's result is the
// run's report.
package router

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

// TextFile holds the router's copy.
const TextFile = "router.json"

// ErrText is returned when the router's copy is incomplete.
var ErrText = errors.New("router: text needs finished, failed, branch, unchanged, declined, background, letter, " +
	"applied, not_applied, reviewing, kept, waited and user_spoke")

// ErrNesting refuses a spawn from an agent swarm.nesting keeps from
// starting agents.
var ErrNesting = errors.New("agents at this depth may not start agents (swarm.nesting)")

// Text is the router's copy: a run's one-line summary and what the
// spawn tools tell the model.
type Text struct {
	// Finished takes the agents run and the layers.
	Finished string `json:"finished"`
	// Failed takes the layer that stopped and the error.
	Failed string `json:"failed"`
	// Partial is a run where some steps failed: it takes the agents that
	// passed, all agents, then the failed steps.
	Partial string `json:"partial"`
	// FailedStep names one failed step: its ID, then why.
	FailedStep string `json:"failed_step"`
	// Join separates the failed steps.
	Join string `json:"join"`
	// Branch follows either when agents merged work: it takes the
	// branch that holds it.
	Branch string `json:"branch"`
	// Unchanged follows either when the run had a branch but no agent
	// changed a file.
	Unchanged string `json:"unchanged"`
	// Declined is the tool result when the user declined the card.
	Declined string `json:"declined"`
	// Background notes, in the first report of a run that goes on
	// without its caller, where its final report will arrive.
	Background string `json:"background"`
	// Letter frames such a run's report in the caller's mailbox: it
	// takes the run's label, then the report.
	Letter string `json:"letter"`
	// Waited notes that wait_run timed out with the run still going;
	// UserSpoke that the user's message ended the wait.
	Waited    string `json:"waited"`
	UserSpoke string `json:"user_spoke"`
	// Applied tells the model the user applied a followed run's branch:
	// it takes what the apply said.
	Applied string `json:"applied"`
	// NotApplied tells it the apply failed: it takes why, then the
	// run's label.
	NotApplied string `json:"not_applied"`
	// Reviewing and Kept tell it the user kept the branch, to review it
	// in /diff or for later: they take the run's label.
	Reviewing string `json:"reviewing"`
	Kept      string `json:"kept"`
}

// LoadText reads the router's copy from fsys.
func LoadText(fsys fs.FS) (Text, error) {
	var t Text
	if err := assets.Decode(fsys, TextFile, &t); err != nil {
		return Text{}, fmt.Errorf("router: %w", err)
	}
	if t.Finished == "" || t.Failed == "" || t.Partial == "" || t.FailedStep == "" || t.Join == "" ||
		t.Branch == "" || t.Unchanged == "" ||
		t.Declined == "" || t.Background == "" || t.Letter == "" ||
		t.Applied == "" || t.NotApplied == "" || t.Reviewing == "" || t.Kept == "" ||
		t.Waited == "" || t.UserSpoke == "" {
		return Text{}, ErrText
	}
	return t, nil
}

// Single runs the main agent's turns: on a prompt, or on the letters
// waiting for it.
type Single interface {
	Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error]
	Wake(ctx context.Context) iter.Seq2[domain.Chunk, error]
}

// Publisher receives a swarm's events.
type Publisher = runs.Publisher

// RunFunc runs a validated plan as run, publishing its events to
// events (which reach the bus and the turn's progress).
type RunFunc func(ctx context.Context, p plan.Plan, run domain.RunID, events Publisher) (executor.Result, error)

// Router implements the shell's Runner and the spawn tools' Spawner.
type Router struct {
	Planner plan.Planner
	// Asker puts the consent card up; with AskFirst false, or no Asker,
	// a spawn runs at the proposed size without asking.
	Asker    consent.Asker
	AskFirst bool
	// Validate checks a plan before it runs (the verifier suite).
	Validate func(plan.Plan) error
	Run      RunFunc
	// Runs owns the session's swarm runs and caps how many are live.
	Runs *runs.Manager
	// Session names the session runs belong to; nil leaves it empty.
	Session func() domain.SessionID
	Single  Single
	Text    Text
	// Ready, when set, says why no turn can run now, such as
	// ports.ErrNoAPIKey. It is asked first, so a turn that cannot run
	// fails before any request.
	Ready func(context.Context) error
	// MaxAgents caps the swarm size the model asks for
	// (swarm.max_agents); 0 is no cap.
	MaxAgents int
	// Nesting is how many levels below the main agent may start agents
	// themselves (swarm.nesting).
	Nesting int
	// AnswerRunes caps each step's answer in a report
	// (swarm.answer_runes).
	AnswerRunes int
	// Land, when set, takes runs' branches: it remembers every run that
	// changed files for /merge, and a run the caller followed is settled
	// by Apply (swarm.apply), asking through Offerer.
	Land    Lander
	Apply   config.ApplyMode
	Offerer consent.Offerer
	// Deliver, when set, posts a background run's report to the agent
	// that started it, as a letter from the run. MaxLetter bounds the
	// letter's bytes (mailbox.max_letter); 0 is no bound.
	Deliver   func(from, to domain.AgentID, text string) error
	MaxLetter int
	// Detach, when set, says whose runs go on beside their turns: the
	// spawn tools return once the run has started, and its report is
	// held for the caller's next turn (the shell's main agent). Other
	// callers follow their runs to the end.
	Detach func(caller domain.AgentID) bool
	// WaitTimeout caps wait_run (swarm.wait_timeout); 0 is no cap.
	WaitTimeout time.Duration

	mu sync.Mutex
	// depths is each live run's depth: 1 for the main agent's runs.
	depths map[domain.RunID]int
	// detached are the runs that go on beside their caller's turns,
	// oldest first, until their reports reach it.
	detached []*job
	// ready is signalled, coalesced, when a detached run ends.
	ready chan struct{}
	// spoke is closed when the user speaks to a waiting caller; waiters
	// counts the waits listening for it.
	spoke   chan struct{}
	waiters int
}

var _ tools.Spawner = (*Router)(nil)

// Send implements the shell's Runner: the main agent's turn, once the
// router is ready.
func (r *Router) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if r.Ready != nil {
			if err := r.Ready(ctx); err != nil {
				yield(nil, err)
				return
			}
		}
		// Reports of runs that ended since the last turn join it first.
		if !r.settle(ctx, yield) {
			return
		}
		for c, err := range r.Single.Send(ctx, text) {
			if !yield(c, err) {
				return
			}
		}
	}
}

// Spawn implements tools.Spawner: it plans req (or makes it a one-step
// plan), asks the user when AskFirst is set, runs it and returns the
// run's report. Progress streams into the caller's turn. A declined
// card is a report saying so.
func (r *Router) Spawn(ctx context.Context, req tools.SpawnRequest) (string, error) {
	depth, err := r.admit(req.Caller)
	if err != nil {
		return "", err
	}
	// A caller with a liveness lease (a nested step agent) waits on
	// purpose: for the user's answer, then for its run.
	defer liveness.Hold(ctx)()
	show := chat.Show(ctx)
	p, ok, err := r.prepare(ctx, req, show)
	if err != nil || !ok {
		if err == nil {
			return r.Text.Declined, nil
		}
		return "", err
	}
	return r.start(ctx, req, p, depth, show)
}

// MaySpawn reports whether agent may start agents: the main agent
// always, a step agent while swarm.nesting allows its depth.
func (r *Router) MaySpawn(agent domain.AgentID) bool {
	_, err := r.admit(agent)
	return err == nil
}

// admit returns the depth a run agent starts would have, or ErrNesting.
func (r *Router) admit(agent domain.AgentID) (int, error) {
	d := r.depth(agent)
	if d > r.Nesting {
		return 0, fmt.Errorf("%w: depth %d, limit %d", ErrNesting, d, r.Nesting)
	}
	return d + 1, nil
}

// depth is how far below the main agent agent runs: 0 for any agent
// that is not a step agent, its run's depth for a step agent, and past
// any limit for a step agent of a run the router does not know.
func (r *Router) depth(agent domain.AgentID) int {
	run, ok := executor.RunOf(agent)
	if !ok {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.depths[run]; ok {
		return d
	}
	return r.Nesting + 1
}

func (r *Router) enter(run domain.RunID, depth int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.depths == nil {
		r.depths = map[domain.RunID]int{}
	}
	r.depths[run] = depth
}

func (r *Router) leave(run domain.RunID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.depths, run)
}

// prepare plans req and puts it to the user. ok is false when the user
// declined. Planning calls stream to show.
func (r *Router) prepare(ctx context.Context, req tools.SpawnRequest, show func(domain.Chunk) bool) (plan.Plan, bool, error) {
	p, err := r.plan(ctx, req, req.Agents, show)
	if err != nil {
		return plan.Plan{}, false, err
	}
	if r.AskFirst && r.Asker != nil {
		proposed := p.Steps()
		a, err := r.Asker.Consent(ctx, consent.Question{Task: req.Task, Agents: proposed})
		if err != nil || !a.Swarm {
			return plan.Plan{}, false, err
		}
		if !req.Single && a.Agents > 0 && a.Agents != proposed {
			if p, err = r.plan(ctx, req, a.Agents, show); err != nil {
				return plan.Plan{}, false, err
			}
		}
	}
	if r.Validate != nil {
		if err := r.Validate(p); err != nil {
			return plan.Plan{}, false, err
		}
	}
	return p, true, nil
}

// plan is req's plan at agents steps (0: the planner's choice); a
// single agent's is one step of its category, with no planning call.
func (r *Router) plan(ctx context.Context, req tools.SpawnRequest, agents int, show func(domain.Chunk) bool) (plan.Plan, error) {
	if req.Single {
		c, err := plan.ParseCategory(req.Category)
		if err != nil {
			return plan.Plan{}, err
		}
		return plan.Build(req.Task, []plan.Step{{ID: domain.StepID(c.String()), Category: c, Brief: req.Task, Scope: req.Scope}})
	}
	if r.MaxAgents > 0 && agents > r.MaxAgents {
		agents = r.MaxAgents
	}
	return r.Planner.Plan(ctx, plan.Request{Task: req.Task, Agents: agents, Observe: show})
}

// start runs p as a run of req at depth. In the foreground it follows
// the run, streaming its progress, and returns its report; in the
// background (asked for, or the turn sent there with
// domain.ErrBackground) it returns at once and the report is delivered
// when the run ends.
func (r *Router) start(ctx context.Context, req tools.SpawnRequest, p plan.Plan, depth int, show func(domain.Chunk) bool) (string, error) {
	var session domain.SessionID
	if r.Session != nil {
		session = r.Session()
	}
	tr := newTracker()
	j := &job{caller: req.Caller, tracker: tr}
	// The run outlives the caller's turn: it must not reach the turn.
	run, err := r.Runs.Start(chat.WithShow(ctx, nil), session, req.Task, tr, func(ctx context.Context, id domain.RunID, events runs.Publisher) (string, error) {
		r.enter(id, depth)
		defer r.leave(id)
		res, err := r.Run(ctx, p, id, events)
		r.land(id, r.label(id), res, err)
		summary := r.summary(res, err)
		r.ended(ctx, j, id, summary, res, err)
		return summary, err
	})
	if err != nil {
		return "", err
	}
	show(domain.SwarmProgress{Call: req.Call, Label: run.Label})
	if r.Detach != nil && r.Detach(req.Caller) && r.hold(j, run) {
		return r.started(run, p), nil
	}
	for {
		select {
		case <-tr.changed:
			if !show(tr.snapshot(req.Call, run.Label)) {
				return r.stop(ctx, run, j)
			}
		case <-run.Done():
			show(tr.snapshot(req.Call, run.Label))
			return r.finished(ctx, run, j)
		case <-ctx.Done():
			return r.stop(ctx, run, j)
		}
	}
}

// stop ends following run when the turn ended: a turn sent to the
// background lets the run go on, any other end cancels and joins it.
func (r *Router) stop(ctx context.Context, run *runs.Run, j *job) (string, error) {
	if errors.Is(context.Cause(ctx), domain.ErrBackground) {
		if j.detach(run, false) {
			return r.backgrounded(run), nil
		}
		return r.finished(ctx, run, j)
	}
	cause := context.Cause(ctx)
	run.CancelWith(cause)
	<-run.Done()
	if cause != nil {
		return "", cause
	}
	return "", runs.ErrCancelled
}

// finished is the report of a run that ended; a failed run's report
// comes with its error, so the call shows as failed. A run whose agents
// changed files is settled first: its branch is applied, offered to the
// user or kept, by swarm.apply, and the report says which.
func (r *Router) finished(ctx context.Context, run *runs.Run, j *job) (string, error) {
	summary, err := run.Result()
	if run.Status() == domain.RunCancelled {
		return "", err
	}
	res := j.result()
	next := r.next(ctx, run.ID, run.Label, res, err)
	if run.Status() == domain.RunPartial {
		// Some steps passed: the report carries their answers and the
		// failures, and the call itself succeeded.
		err = nil
	}
	return r.report(run.ID, run.Label, run.Status(), summary, res, r.AnswerRunes, next), err
}

// label is the live run id's label.
func (r *Router) label(id domain.RunID) string {
	if run, ok := r.Runs.Get(id); ok {
		return run.Label
	}
	return string(id)
}

// backgrounded is the first report of a run that goes on without the
// caller.
func (r *Router) backgrounded(run *runs.Run) string {
	return encode(report{Run: run.ID, Label: run.Label, Status: run.Status().String(), Note: r.Text.Background})
}

// deliver posts the report of a run that went on without its caller to
// the agent that started it, shortening step answers until the letter
// fits. next says what became of the run's branch.
func (r *Router) deliver(to domain.AgentID, run domain.RunID, label string, status domain.RunStatus, summary string, res executor.Result, next string) {
	if r.Deliver == nil {
		return
	}
	runes := r.AnswerRunes
	for {
		text := fmt.Sprintf(r.Text.Letter, label, r.report(run, label, status, summary, res, runes, next))
		if r.MaxLetter <= 0 || len(text) <= r.MaxLetter || runes == 0 {
			// A letter that cannot be posted (the caller ended, its box
			// is full) is lost; the run's summary is still on the bus.
			_ = r.Deliver(domain.Runs, to, truncateBytes(text, r.MaxLetter))
			return
		}
		runes /= 2
	}
}

// summary is a run's one-line outcome and where its work is. A partial
// run names its failed steps and why, compactly.
func (r *Router) summary(res executor.Result, err error) string {
	if errors.Is(err, domain.ErrPartial) {
		passed, total := 0, 0
		var failed []string
		for _, l := range res.Layers {
			passed += l.Passed()
			total += len(l.Steps)
			for _, s := range l.Failed() {
				failed = append(failed, fmt.Sprintf(r.Text.FailedStep, s.Step.ID, s.Note))
			}
		}
		return fmt.Sprintf(r.Text.Partial, passed, total, strings.Join(failed, r.Text.Join)) + r.work(res.Work)
	}
	if err != nil {
		var layer domain.LayerID
		if n := len(res.Layers); n > 0 {
			layer = res.Layers[n-1].Layer
		}
		return fmt.Sprintf(r.Text.Failed, layer, err) + r.work(res.Work)
	}
	agents := 0
	for _, l := range res.Layers {
		agents += len(l.Steps)
	}
	return fmt.Sprintf(r.Text.Finished, agents, len(res.Layers)) + r.work(res.Work)
}

// work says where a run's result is: the branch holding the agents'
// merged work, that no file changed, or nothing when the run shared the
// workspace.
func (r *Router) work(w executor.Work) string {
	switch {
	case w.Branch == "":
		return ""
	case w.Changed:
		return fmt.Sprintf(r.Text.Branch, w.Branch)
	default:
		return r.Text.Unchanged
	}
}

// job is what a spawn and its run share: whether the caller still
// follows the run, whether its report waits for the caller's next turn,
// and the run's outcome once it ends.
type job struct {
	caller  domain.AgentID
	tracker *tracker

	mu       sync.Mutex
	done     bool
	detached bool
	held     bool
	run      *runs.Run
	status   domain.RunStatus
	summary  string
	res      executor.Result
	err      error
}

// finish records the run's outcome. detached says the caller no longer
// follows it; held that its report waits for the caller's next turn.
func (j *job) finish(status domain.RunStatus, summary string, res executor.Result, err error) (detached, held bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if status == domain.RunPartial {
		// Some steps passed: the report carries them and the failures,
		// and waiting on the run succeeds.
		err = nil
	}
	j.done, j.status, j.summary, j.res, j.err = true, status, summary, res, err
	return j.detached, j.held
}

// detach lets the run go on without the caller; held keeps its report
// for the caller's next turn rather than posting it at once. It reports
// false when the run has already ended: then the caller reports it
// itself.
func (j *job) detach(run *runs.Run, held bool) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.done {
		return false
	}
	j.detached, j.held, j.run = true, held, run
	return true
}

// ended reports whether the run has ended.
func (j *job) ended() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

func (j *job) result() executor.Result {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.res
}

// tracker folds a run's events into its progress. It signals changed,
// coalesced, so a busy swarm costs the shell one redraw per pull.
type tracker struct {
	mu      sync.Mutex
	layers  []domain.LayerProgress
	where   map[domain.AgentID][2]int
	changed chan struct{}
}

func newTracker() *tracker {
	return &tracker{where: map[domain.AgentID][2]int{}, changed: make(chan struct{}, 1)}
}

// Publish implements Publisher.
func (t *tracker) Publish(e domain.Event) int {
	t.mu.Lock()
	moved := t.apply(e)
	t.mu.Unlock()
	if moved {
		select {
		case t.changed <- struct{}{}:
		default:
		}
	}
	return 1
}

// apply folds e in and reports whether the progress changed.
func (t *tracker) apply(e domain.Event) bool {
	switch e := e.(type) {
	case domain.PlanReady:
		// Other subscribers share e's slices: keep a copy to change.
		t.layers = clone(e.Layers)
		for i, l := range t.layers {
			for j, s := range l.Steps {
				t.where[s.Agent] = [2]int{i, j}
			}
		}
	case domain.LayerChanged:
		if e.Agent != "" {
			return false
		}
		for i := range t.layers {
			if l := &t.layers[i]; l.Layer == e.Layer {
				l.Status, l.Done, l.Total = e.Status, e.Done, e.Total
				return true
			}
		}
		return false
	case domain.AgentStatusChanged:
		s := t.step(e.Agent)
		if s == nil {
			return false
		}
		s.Status = e.Status
		if e.Note != "" {
			s.Note = e.Note
		}
	case domain.AgentSaid:
		s := t.step(e.Agent)
		if s == nil {
			return false
		}
		s.Note = e.Text
	default:
		return false
	}
	return true
}

func (t *tracker) step(agent domain.AgentID) *domain.StepProgress {
	at, ok := t.where[agent]
	if !ok {
		return nil
	}
	return &t.layers[at[0]].Steps[at[1]]
}

// snapshot returns a copy of the progress the shell may keep, shown on
// call's line under label.
func (t *tracker) snapshot(call domain.ToolCallID, label string) domain.SwarmProgress {
	t.mu.Lock()
	defer t.mu.Unlock()
	return domain.SwarmProgress{Call: call, Label: label, Layers: clone(t.layers)}
}

// clone deep-copies layers.
func clone(layers []domain.LayerProgress) []domain.LayerProgress {
	out := make([]domain.LayerProgress, len(layers))
	for i, l := range layers {
		l.Steps = append([]domain.StepProgress(nil), l.Steps...)
		out[i] = l
	}
	return out
}
