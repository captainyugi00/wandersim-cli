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
type Publisher interface{ Publish(e domain.Event) int }

// RunFunc runs a validated plan, publishing its events to progress as
// well as wherever the run publishes them.
type RunFunc func(ctx context.Context, p plan.Plan, progress Publisher) (executor.Result, error)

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
	Single   Single
	Text     Text
}

// Send implements the shell's Runner: it routes text and streams the
// chosen path's turn.
func (r *Router) Send(ctx context.Context, text string) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		p, ok, err := r.route(ctx, text)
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
		r.swarm(ctx, p, yield)
	}
}

// route decides the path. ok is true with the plan to run when the
// prompt goes to the swarm.
func (r *Router) route(ctx context.Context, text string) (plan.Plan, bool, error) {
	agentic, score, err := r.Detector.Agentic(ctx, text)
	if err != nil || !agentic {
		return plan.Plan{}, false, err
	}
	p, err := r.Planner.Plan(ctx, plan.Request{Task: text})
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
			if p, err = r.Planner.Plan(ctx, plan.Request{Task: text, Agents: a.Agents}); err != nil {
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

// outcome is how a run ended.
type outcome struct {
	res executor.Result
	err error
}

// swarm runs p while yielding its progress, then a summary. The run is
// cancelled and joined if the consumer stops early, so nothing outlives
// the turn.
func (r *Router) swarm(ctx context.Context, p plan.Plan, yield func(domain.Chunk, error) bool) {
	ctx, cancel := context.WithCancel(ctx)
	tr := newTracker()
	done := make(chan outcome, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := r.Run(ctx, p, tr)
		done <- outcome{res, err}
	}()
	defer func() {
		cancel()
		wg.Wait()
	}()
	for {
		select {
		case <-tr.changed:
			if !yield(tr.snapshot(), nil) {
				return
			}
		case o := <-done:
			if !yield(tr.snapshot(), nil) {
				return
			}
			r.finish(ctx, o, yield)
			return
		}
	}
}

// finish yields the run's summary, or its error when ctx ended.
func (r *Router) finish(ctx context.Context, o outcome, yield func(domain.Chunk, error) bool) {
	if o.err != nil && ctx.Err() != nil {
		yield(nil, o.err)
		return
	}
	if o.err != nil {
		var layer domain.LayerID
		if n := len(o.res.Layers); n > 0 {
			layer = o.res.Layers[n-1].Layer
		}
		yield(domain.TextDelta{Text: fmt.Sprintf(r.Text.Failed, layer, o.err) + r.work(o.res.Work)}, nil)
		return
	}
	agents := 0
	for _, l := range o.res.Layers {
		agents += len(l.Steps)
	}
	yield(domain.TextDelta{Text: fmt.Sprintf(r.Text.Finished, agents, len(o.res.Layers)) + r.work(o.res.Work)}, nil)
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
