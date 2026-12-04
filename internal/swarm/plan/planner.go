package plan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Request asks a planner to slice a task.
type Request struct {
	Task string
	// Agents is the swarm size the user chose: the number of steps the
	// plan should have. Zero lets the planner decide.
	Agents int
	// Observe, when set, is shown what the planning call streams for
	// display (thinking, reconnects); returning false stops planning.
	Observe func(domain.Chunk) bool
}

// Planner slices a task into a plan. The model planner implements it
// with the wandersim API; the scripted planner serves the mock provider
// only (the composition root picks one per provider mode).
type Planner interface {
	Plan(ctx context.Context, r Request) (Plan, error)
}

// ScriptsFile holds the scripted planner's templates, relative to the
// asset root.
const ScriptsFile = "fixtures/plans.json"

// Template is one scripted plan, chosen when the task contains any of
// Match (case-insensitive whole words). The template with no Match is
// the fallback.
type Template struct {
	Name  string         `json:"name"`
	Match []string       `json:"match"`
	Steps []TemplateStep `json:"steps"`
}

// TemplateStep is a step that may fan out: a fan step is copied so the
// plan uses every agent the user asked for.
type TemplateStep struct {
	Step
	Fan bool `json:"fan,omitempty"`
}

// Scripts are the scripted planner's templates.
type Scripts struct {
	// Part labels a fanned-out copy's brief: the brief, the copy's
	// number and the number of copies.
	Part  string     `json:"part"`
	Plans []Template `json:"plans"`
}

// Errors from the scripted planner.
var (
	ErrNoFallback = errors.New("plan: no fallback template (one must have no match words)")
	ErrNoPart     = errors.New("plan: scripts need a part format")
)

// LoadScripts reads the scripted planner's templates.
func LoadScripts(fsys fs.FS) (Scripts, error) {
	var s Scripts
	if err := assets.Decode(fsys, ScriptsFile, &s); err != nil {
		return Scripts{}, fmt.Errorf("plan: %w", err)
	}
	return s, nil
}

// Scripted plans from templates, deterministically.
type Scripted struct {
	scripts  Scripts
	fallback Template
}

var _ Planner = (*Scripted)(nil)

// NewScripted checks every template builds a valid plan and returns the
// planner.
func NewScripted(s Scripts) (*Scripted, error) {
	if s.Part == "" {
		return nil, ErrNoPart
	}
	i := slices.IndexFunc(s.Plans, func(t Template) bool { return len(t.Match) == 0 })
	if i < 0 {
		return nil, ErrNoFallback
	}
	p := &Scripted{scripts: s, fallback: s.Plans[i]}
	for _, t := range s.Plans {
		if _, err := Build(t.Name, p.expand(t, 0)); err != nil {
			return nil, fmt.Errorf("plan: template %q: %w", t.Name, err)
		}
	}
	return p, nil
}

// Plan picks the template matching the task and fans it out to the
// requested number of agents.
func (p *Scripted) Plan(ctx context.Context, r Request) (Plan, error) {
	if err := ctx.Err(); err != nil {
		return Plan{}, err
	}
	return Build(r.Task, p.expand(p.pick(r.Task), r.Agents))
}

// pick returns the first template with a match word in task.
func (p *Scripted) pick(task string) Template {
	words := Words(task)
	for _, t := range p.scripts.Plans {
		for _, w := range t.Match {
			if slices.Contains(words, w) {
				return t
			}
		}
	}
	return p.fallback
}

// Words splits text into lowercase words of letters and digits.
func Words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// fanSeparator joins a fanned step's ID and its copy number.
const fanSeparator = "."

// expand turns a template into steps, copying fan steps so there are
// agents steps in all (when agents exceeds the template's size).
// Dependencies on a fanned step become dependencies on every copy.
func (p *Scripted) expand(t Template, agents int) []Step {
	copies := p.copies(t, agents)
	ids := make(map[domain.StepID][]domain.StepID, len(t.Steps))
	for i, ts := range t.Steps {
		if copies[i] == 1 {
			ids[ts.ID] = []domain.StepID{ts.ID}
			continue
		}
		for k := range copies[i] {
			ids[ts.ID] = append(ids[ts.ID], ts.ID+domain.StepID(fanSeparator+strconv.Itoa(k+1)))
		}
	}
	var out []Step
	for i, ts := range t.Steps {
		var deps []domain.StepID
		for _, d := range ts.Deps {
			if got, ok := ids[d]; ok {
				deps = append(deps, got...)
			} else {
				deps = append(deps, d) // unknown: Build reports it
			}
		}
		for k, id := range ids[ts.ID] {
			s := ts.Step
			s.ID, s.Deps = id, deps
			if copies[i] > 1 {
				s.Brief = fmt.Sprintf(p.scripts.Part, ts.Brief, k+1, copies[i])
			}
			out = append(out, s)
		}
	}
	return out
}

// copies returns how many copies of each template step to make: one,
// plus an even share of the surplus agents for fan steps.
func (*Scripted) copies(t Template, agents int) []int {
	out := make([]int, len(t.Steps))
	var fans []int
	for i, ts := range t.Steps {
		out[i] = 1
		if ts.Fan {
			fans = append(fans, i)
		}
	}
	surplus := agents - len(t.Steps)
	if surplus <= 0 || len(fans) == 0 {
		return out
	}
	for k, i := range fans {
		out[i] += surplus / len(fans)
		if k < surplus%len(fans) {
			out[i]++
		}
	}
	return out
}
