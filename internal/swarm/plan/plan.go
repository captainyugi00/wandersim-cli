// Package plan models how the swarm slices a task: a plan is ordered
// layers of categorised steps. Steps in one layer depend only on steps in
// earlier layers, so a layer's steps can run in parallel and a layer can
// be verified as a whole before the next one starts.
//
// Build turns a flat list of steps with dependencies into layers (DAG
// layering), rejecting cycles, unknown dependencies and duplicate IDs.
// A Planner produces plans: the model planner asks the model for one,
// and the scripted planner, for the mock provider only, fills templates.
package plan

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// Category is the kind of work a step does. Verifiers are chosen per
// category.
type Category uint8

// Categories, in the order a task usually moves through them.
const (
	Explore Category = iota
	Design
	Implement
	Test
	Verify
	Document
)

var categories = enum.New[Category]("step category",
	"explore", "design", "implement", "test", "verify", "document")

func (c Category) String() string                { return categories.Name(c) }
func (c Category) Valid() bool                   { return categories.Valid(c) }
func (c Category) MarshalText() ([]byte, error)  { return []byte(c.String()), nil }
func (c *Category) UnmarshalText(b []byte) error { return categories.Unmarshal(c, b) }

// ParseCategory returns the category named s.
func ParseCategory(s string) (Category, error) { return categories.Parse(s) }

// Categories lists every category in order.
func Categories() []Category { return categories.All() }

// VerifierName names a verifier in the verifier registry.
type VerifierName string

// Check is one verification a step must pass: a verifier and its
// arguments (such as the paths a file-exists check looks for).
type Check struct {
	Verifier VerifierName `json:"verifier"`
	Args     []string     `json:"args,omitempty"`
}

// Step is one short-lived agent's unit of work.
type Step struct {
	ID       domain.StepID `json:"id"`
	Category Category      `json:"category"`
	// Brief is what the step's agent is asked to do.
	Brief string          `json:"brief"`
	Deps  []domain.StepID `json:"deps,omitempty"`
	// Scope lists the workspace paths (globs) the step may change.
	Scope []string `json:"scope,omitempty"`
	// Checks are verifications on top of the category's defaults.
	Checks []Check `json:"checks,omitempty"`
}

// Layer is a set of steps that can run in parallel.
type Layer struct {
	ID    domain.LayerID
	Steps []Step
}

// Plan is a task sliced into ordered layers.
type Plan struct {
	Task   string
	Layers []Layer
}

// Steps counts the steps in every layer: the number of agents the plan
// runs.
func (p Plan) Steps() int {
	n := 0
	for _, l := range p.Layers {
		n += len(l.Steps)
	}
	return n
}

// Errors.
var (
	ErrEmpty      = errors.New("plan: no steps")
	ErrEmptyLayer = errors.New("plan: empty layer")
	ErrNoID       = errors.New("plan: step without an id")
	ErrStepID     = errors.New("plan: step id may hold only lowercase letters, digits, '.', '-' and '_'")
	ErrNoBrief    = errors.New("plan: step without a brief")
	ErrCategory   = errors.New("plan: unknown category")
	ErrDuplicate  = errors.New("plan: duplicate step id")
	ErrUnknownDep = errors.New("plan: unknown dependency")
	ErrCycle      = errors.New("plan: dependency cycle")
	ErrOrder      = errors.New("plan: step depends on a step in its own or a later layer")
)

// layerPrefix starts every layer ID; the layer's 1-based index follows.
const layerPrefix = "layer-"

// LayerID returns the ID of the layer at 0-based index i.
func LayerID(i int) domain.LayerID {
	return domain.NewID[domain.LayerID](layerPrefix + strconv.Itoa(i+1))
}

// Build layers steps by dependency depth: a step lands in the layer after
// the deepest step it depends on. Steps keep their input order within a
// layer.
func Build(task string, steps []Step) (Plan, error) {
	if len(steps) == 0 {
		return Plan{}, ErrEmpty
	}
	index := make(map[domain.StepID]int, len(steps))
	for i, s := range steps {
		if err := checkStep(s); err != nil {
			return Plan{}, err
		}
		if _, dup := index[s.ID]; dup {
			return Plan{}, fmt.Errorf("%w: %s", ErrDuplicate, s.ID)
		}
		index[s.ID] = i
	}
	for _, s := range steps {
		for _, d := range s.Deps {
			if _, ok := index[d]; !ok {
				return Plan{}, fmt.Errorf("%w: %s needs %s", ErrUnknownDep, s.ID, d)
			}
		}
	}
	depth, err := depths(steps, index)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Task: task, Layers: make([]Layer, slices.Max(depth)+1)}
	for i := range p.Layers {
		p.Layers[i].ID = LayerID(i)
	}
	for i, s := range steps {
		p.Layers[depth[i]].Steps = append(p.Layers[depth[i]].Steps, s)
	}
	return p, nil
}

// depths computes each step's layer with Kahn's algorithm; steps left
// over when no more can be placed form a cycle.
func depths(steps []Step, index map[domain.StepID]int) ([]int, error) {
	pending := make([]int, len(steps))
	dependents := make([][]int, len(steps))
	for i, s := range steps {
		for _, d := range slices.Compact(slices.Sorted(slices.Values(s.Deps))) {
			pending[i]++
			dependents[index[d]] = append(dependents[index[d]], i)
		}
	}
	depth := make([]int, len(steps))
	var ready []int
	for i, n := range pending {
		if n == 0 {
			ready = append(ready, i)
		}
	}
	placed := 0
	for len(ready) > 0 {
		i := ready[0]
		ready = ready[1:]
		placed++
		for _, j := range dependents[i] {
			depth[j] = max(depth[j], depth[i]+1)
			if pending[j]--; pending[j] == 0 {
				ready = append(ready, j)
			}
		}
	}
	if placed < len(steps) {
		var stuck []string
		for i, n := range pending {
			if n > 0 {
				stuck = append(stuck, string(steps[i].ID))
			}
		}
		return nil, fmt.Errorf("%w among %s", ErrCycle, strings.Join(stuck, ", "))
	}
	return depth, nil
}

func checkStep(s Step) error {
	switch {
	case s.ID == "":
		return ErrNoID
	case strings.ContainsFunc(string(s.ID), badIDRune):
		return fmt.Errorf("%w: %q", ErrStepID, s.ID)
	case strings.TrimSpace(s.Brief) == "":
		return fmt.Errorf("%w: %s", ErrNoBrief, s.ID)
	case !s.Category.Valid():
		return fmt.Errorf("%w: %s", ErrCategory, s.ID)
	}
	return nil
}

// badIDRune reports a rune a step ID may not hold: IDs name agents
// ("run/step"), worktrees and branches, so only lowercase ASCII letters,
// digits, '.', '-' and '_' are allowed.
func badIDRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		return false
	}
	return true
}

// Validate checks a plan built elsewhere, such as one a model wrote: it
// must have steps, no empty layers, unique valid steps, and every
// dependency in an earlier layer.
func (p Plan) Validate() error {
	if p.Steps() == 0 {
		return ErrEmpty
	}
	all := map[domain.StepID]bool{}
	for _, l := range p.Layers {
		for _, s := range l.Steps {
			if err := checkStep(s); err != nil {
				return err
			}
			if all[s.ID] {
				return fmt.Errorf("%w: %s", ErrDuplicate, s.ID)
			}
			all[s.ID] = true
		}
	}
	earlier := map[domain.StepID]bool{}
	for li, l := range p.Layers {
		if len(l.Steps) == 0 {
			return fmt.Errorf("%w: %d", ErrEmptyLayer, li+1)
		}
		for _, s := range l.Steps {
			for _, d := range s.Deps {
				switch {
				case !all[d]:
					return fmt.Errorf("%w: %s needs %s", ErrUnknownDep, s.ID, d)
				case !earlier[d]:
					return fmt.Errorf("%w: %s needs %s", ErrOrder, s.ID, d)
				}
			}
		}
		for _, s := range l.Steps {
			earlier[s.ID] = true
		}
	}
	return nil
}
