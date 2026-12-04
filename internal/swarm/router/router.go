// Package router sends each prompt down one of two paths: a single
// agent's turn, or a swarm. Prompts the intent detector finds agentic
// are planned, put to the user when swarm.ask_first is set, and run
// layer by layer; the turn then streams the swarm's progress.
package router

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/intent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
)

// TextFile holds the router's copy.
const TextFile = "router.json"

// ErrText is returned when the router's copy is incomplete.
var ErrText = errors.New("router: text needs finished, failed, branch and unchanged")

// Text is the summary a swarm turn ends with.
type Text struct {
	// Finished takes the agents run and the layers.
	Finished string `json:"finished"`
	// Failed takes the layer that stopped and the error.
	Failed string `json:"failed"`
	// Branch follows either when agents merged work: it takes the
	// branch that holds it.
	Branch string `json:"branch"`
	// Unchanged follows either when the run had a branch but no agent
	// changed a file.
	Unchanged string `json:"unchanged"`
}

// LoadText reads the router's copy from fsys.
func LoadText(fsys fs.FS) (Text, error) {
	var t Text
	if err := assets.Decode(fsys, TextFile, &t); err != nil {
		return Text{}, fmt.Errorf("router: %w", err)
	}
	if t.Finished == "" || t.Failed == "" || t.Branch == "" || t.Unchanged == "" {
		return Text{}, ErrText
	}
	return t, nil
}

// Single runs a prompt as one agent's turn.
type Single interface {
	Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error]
}

// Publisher receives a swarm's events.
type Publisher = runs.Publisher

// RunFunc runs a validated plan as run, publishing its events to
// events (which reach the bus and the turn's progress).
type RunFunc func(ctx context.Context, p plan.Plan, run domain.RunID, events Publisher) (executor.Result, error)

// Router implements the shell's Runner.
type Router struct {
	Detector intent.Detector
	Planner  plan.Planner
	// Asker puts the consent card up; with AskFirst false, or no Asker,
	// agentic prompts go to the swarm at the proposed size.
	Asker    intent.Asker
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
	// fails before intent detection, planning, the consent card, or any
	// request.
	Ready func(context.Context) error
}

// Send implements the shell's Runner: it routes text and streams the
// chosen path's turn.
func (r *Router) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if r.Ready != nil {
			if err := r.Ready(ctx); err != nil {
				yield(nil, err)
				return
			}
		}
		// The planning call's thinking streams into the turn like any
		// model call's; once the consumer stops, nothing more is yielded.
		live := true
		show := func(c domain.Chunk) bool {
			live = live && yield(c, nil)
			return live
		}
		p, ok, err := r.route(ctx, text, show)
		if !live {
			return
		}
		if err != nil {
			yield(nil, err)
			return
		}
		if !ok {
			for c, err := range r.Single.Send(ctx, text) {
				if !yield(c, err) {
					return
				}
			}
			return
		}
		r.swarm(ctx, text, p, yield)
	}
}

// route decides the path. ok is true with the plan to run when the
// prompt goes to the swarm. Planning calls stream to show.
func (r *Router) route(ctx context.Context, text string, show func(domain.Chunk) bool) (plan.Plan, bool, error) {
	agentic, score, err := r.Detector.Agentic(ctx, text)
	if err != nil || !agentic {
		return plan.Plan{}, false, err
	}
	p, err := r.Planner.Plan(ctx, plan.Request{Task: text, Observe: show})
	if err != nil {
		return plan.Plan{}, false, err
	}
	if r.AskFirst && r.Asker != nil {
		proposed := p.Steps()
		a, err := r.Asker.Consent(ctx, intent.Question{Task: text, Score: score, Agents: proposed})
		if err != nil || !a.Swarm {
			return plan.Plan{}, false, err
		}
		if a.Agents > 0 && a.Agents != proposed {
			if p, err = r.Planner.Plan(ctx, plan.Request{Task: text, Agents: a.Agents, Observe: show}); err != nil {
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

// swarm starts p as a run of task and yields its progress, then a
// summary. If the consumer stops early the run is cancelled and joined,
// so nothing outlives the turn, unless the turn's context ended with
// domain.ErrBackground: then the run carries on under the manager.
func (r *Router) swarm(ctx context.Context, task string, p plan.Plan, yield func(domain.Chunk, error) bool) {
	tr := newTracker()
	var session domain.SessionID
	if r.Session != nil {
		session = r.Session()
	}
	run, err := r.Runs.Start(ctx, session, task, tr, func(ctx context.Context, id domain.RunID, events runs.Publisher) (string, error) {
		res, err := r.Run(ctx, p, id, events)
		return r.summary(res, err), err
	})
	if err != nil {
		yield(nil, err)
		return
	}
	defer func() {
		if errors.Is(context.Cause(ctx), domain.ErrBackground) {
			return
		}
		run.Cancel()
		<-run.Done()
	}()
	for {
		select {
		case <-tr.changed:
			if !yield(tr.snapshot(), nil) {
				return
			}
		case <-run.Done():
			if !yield(tr.snapshot(), nil) {
				return
			}
			summary, err := run.Result()
			if run.Status() == domain.RunCancelled {
				yield(nil, err)
				return
			}
			yield(domain.TextDelta{Text: summary}, nil)
			return
		}
	}
}

// summary is a run's one-line outcome and where its work is.
func (r *Router) summary(res executor.Result, err error) string {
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

// snapshot returns a copy of the progress the shell may keep.
func (t *tracker) snapshot() domain.SwarmProgress {
	t.mu.Lock()
	defer t.mu.Unlock()
	return domain.SwarmProgress{Layers: clone(t.layers)}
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
