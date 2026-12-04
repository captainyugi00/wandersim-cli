package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// PromptsFile holds the model planner's prompts, relative to the asset
// root.
const PromptsFile = "planner.json"

// Prompts are what the model planner asks the model.
type Prompts struct {
	// System explains the plan's JSON shape; %s is the category list.
	System string `json:"system"`
	// Task carries the user's task (%s).
	Task string `json:"task"`
	// Exact asks for exactly %d steps; UpTo for at most %d.
	Exact string `json:"exact"`
	UpTo  string `json:"up_to"`
	// Budget is each agent's model-call budget (%d).
	Budget string `json:"budget"`
	// Retry follows a rejected answer; %s is why it was rejected.
	Retry string `json:"retry"`
}

// ErrPrompts is returned when the planner's prompts are incomplete.
var ErrPrompts = fmt.Errorf("plan: %s needs system, task, exact, up_to, budget and retry", PromptsFile)

// LoadPrompts reads the model planner's prompts.
func LoadPrompts(fsys fs.FS) (Prompts, error) {
	var p Prompts
	if err := assets.Decode(fsys, PromptsFile, &p); err != nil {
		return Prompts{}, fmt.Errorf("plan: %w", err)
	}
	if p.System == "" || p.Task == "" || p.Exact == "" || p.UpTo == "" || p.Budget == "" || p.Retry == "" {
		return Prompts{}, ErrPrompts
	}
	return p, nil
}

// Streamer runs one model call: the provider stack (gate, retries) the
// conversations use.
type Streamer interface {
	Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error]
}

// Call is the model and effort a planning call runs on: the session's.
type Call struct {
	Model  domain.ModelID
	Effort domain.Effort
}

// Limits bound what the model may plan.
type Limits struct {
	// MaxAgents caps every plan's steps (swarm.max_agents); 0 is no cap.
	MaxAgents int
	// Proposed caps the steps of a plan the user did not size
	// (swarm.planner.proposed).
	Proposed int
	// MaxSteps is each agent's model-call budget (swarm.max_steps),
	// told to the model so it sizes the steps.
	MaxSteps int
	// Attempts is how many answers the model gets (swarm.planner.attempts).
	Attempts int
}

// ModelOptions configure a model planner.
type ModelOptions struct {
	Provider Streamer
	// Call returns the model and effort to plan with, read per plan.
	Call    func() Call
	Prompts Prompts
	Limits  Limits
	// Check validates a parsed plan beyond its shape, such as the
	// verifier suite knowing every check; nil checks nothing more.
	Check func(Plan) error
	// Spend meters each call's usage; nil meters nothing.
	Spend func(domain.Usage)
	// Slot, when set, holds a model slot for each call.
	Slot func(ctx context.Context) (release func(), err error)
}

// Errors from the model planner.
var (
	ErrNoPlan  = errors.New("plan: the model wrote no valid plan")
	ErrNoJSON  = errors.New("plan: the answer holds no JSON object")
	ErrAgents  = errors.New("plan: wrong number of steps")
	ErrOptions = errors.New("plan: a model planner needs a provider, a call and at least one attempt")
)

// Model plans with the model: it asks for a JSON plan, validates it and,
// when the answer is invalid, asks again with the reason, up to
// Limits.Attempts times. It never falls back to a template.
type Model struct{ o ModelOptions }

var _ Planner = (*Model)(nil)

// NewModel returns a model planner.
func NewModel(o ModelOptions) (*Model, error) {
	if o.Provider == nil || o.Call == nil || o.Limits.Attempts < 1 {
		return nil, ErrOptions
	}
	return &Model{o: o}, nil
}

// size is how many steps a plan for r must have: exactly n, or at most n.
func (m *Model) size(r Request) (n int, exact bool) {
	if r.Agents > 0 {
		return r.Agents, true
	}
	n = m.o.Limits.Proposed
	if c := m.o.Limits.MaxAgents; c > 0 && (n <= 0 || c < n) {
		n = c
	}
	return n, false
}

// ask is the first user message.
func (m *Model) ask(r Request, n int, exact bool) string {
	p := m.o.Prompts
	parts := []string{fmt.Sprintf(p.Task, r.Task)}
	switch {
	case exact:
		parts = append(parts, fmt.Sprintf(p.Exact, n))
	case n > 0:
		parts = append(parts, fmt.Sprintf(p.UpTo, n))
	}
	if m.o.Limits.MaxSteps > 0 {
		parts = append(parts, fmt.Sprintf(p.Budget, m.o.Limits.MaxSteps))
	}
	return strings.Join(parts, "\n\n")
}

// system lists the categories in the system prompt.
func (m *Model) system() string {
	names := make([]string, 0, len(Categories()))
	for _, c := range Categories() {
		names = append(names, c.String())
	}
	return fmt.Sprintf(m.o.Prompts.System, strings.Join(names, ", "))
}

// Plan implements Planner.
func (m *Model) Plan(ctx context.Context, r Request) (Plan, error) {
	n, exact := m.size(r)
	call := m.o.Call()
	req := domain.Request{
		Model: call.Model, Effort: call.Effort, System: m.system(),
		Messages: []domain.Message{{Role: domain.RoleUser, Text: m.ask(r, n, exact)}},
	}
	var last error
	for range m.o.Limits.Attempts {
		text, err := m.call(ctx, req, r.Observe)
		if err != nil {
			return Plan{}, err
		}
		p, err := m.parse(r.Task, text, n, exact)
		if err == nil {
			return p, nil
		}
		last = err
		req.Messages = append(req.Messages,
			domain.Message{Role: domain.RoleAssistant, Text: text},
			domain.Message{Role: domain.RoleUser, Text: fmt.Sprintf(m.o.Prompts.Retry, err)})
	}
	return Plan{}, fmt.Errorf("%w in %d attempts: %w", ErrNoPlan, m.o.Limits.Attempts, last)
}

// call runs one planning call and returns its answer's text. Thinking
// and reconnects go to observe; usage is metered.
func (m *Model) call(ctx context.Context, req domain.Request, observe func(domain.Chunk) bool) (string, error) {
	if m.o.Slot != nil {
		release, err := m.o.Slot(ctx)
		if err != nil {
			return "", err
		}
		defer release()
	}
	var text strings.Builder
	for c, err := range m.o.Provider.Stream(ctx, req) {
		if err != nil {
			return "", err
		}
		show := false
		switch c := c.(type) {
		case domain.TextDelta:
			text.WriteString(c.Text)
		case domain.UsageChunk:
			if m.o.Spend != nil {
				m.o.Spend(c.Usage)
			}
		case domain.ThinkingDelta, domain.Reconnecting, domain.Resumed:
			show = true
		}
		if show && observe != nil && !observe(c) {
			return "", context.Canceled
		}
	}
	return text.String(), nil
}

// wirePlan is the JSON a model writes.
type wirePlan struct {
	Layers []struct {
		Steps []Step `json:"steps"`
	} `json:"layers"`
}

// parse reads the plan out of text, which may wrap the JSON in prose or
// a code fence, and checks it.
func (m *Model) parse(task, text string, n int, exact bool) (Plan, error) {
	w, err := decode(text)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Task: task, Layers: make([]Layer, len(w.Layers))}
	for i, l := range w.Layers {
		p.Layers[i] = Layer{ID: LayerID(i), Steps: l.Steps}
	}
	if err := p.Validate(); err != nil {
		return Plan{}, err
	}
	switch got := p.Steps(); {
	case exact && got != n:
		return Plan{}, fmt.Errorf("%w: %d, want exactly %d", ErrAgents, got, n)
	case n > 0 && got > n:
		return Plan{}, fmt.Errorf("%w: %d, want at most %d", ErrAgents, got, n)
	}
	if m.o.Check != nil {
		if err := m.o.Check(p); err != nil {
			return Plan{}, err
		}
	}
	return p, nil
}

// decode finds the first JSON object in text that reads as a plan with
// layers. Without one it reports the first decoding error.
func decode(text string) (wirePlan, error) {
	var first error
	for i := strings.IndexByte(text, '{'); i >= 0; {
		var w wirePlan
		err := json.NewDecoder(strings.NewReader(text[i:])).Decode(&w)
		switch {
		case err == nil && len(w.Layers) > 0:
			return w, nil
		case first != nil:
		case err != nil:
			first = fmt.Errorf("%w: %w", ErrNoJSON, err)
		default:
			first = ErrEmpty
		}
		next := strings.IndexByte(text[i+1:], '{')
		if next < 0 {
			break
		}
		i += next + 1
	}
	if first == nil {
		first = ErrNoJSON
	}
	return wirePlan{}, first
}
