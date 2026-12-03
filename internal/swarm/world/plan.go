// Package world is the swarm world: agents drawn as pixel-art people in
// a top-down office, one room per plan layer and one desk per step
// category, walking, typing and talking as their events arrive. It is
// fed by domain events (the bus) and laid out from a Plan, and renders
// through the brand pixel renderer. Past a room's capacity agents
// aggregate into counters, so a thousand agents cost what a room full
// does.
package world

import (
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// Category is a step's kind of work; each category gets a desk.
type Category string

// Plan is the world's input contract for layout: the layers of a swarm
// plan, their steps' categories and the agents assigned to them.
// FromPlan converts a swarm plan; until one arrives the world builds
// rooms from LayerChanged events alone.
type Plan struct {
	Layers []Layer
}

// Layer is one dependency layer: a room.
type Layer struct {
	ID    domain.LayerID
	Name  string
	Steps []Step
}

// Step is one unit of work. Agent may be empty until it is assigned.
type Step struct {
	ID       domain.StepID
	Category Category
	Agent    domain.AgentID
}

// FromPlan lays the world out from a swarm plan. assign names the agent
// running each step, when the executor has chosen one; nil leaves steps
// unassigned, and agents then find their room through LayerChanged.
func FromPlan(p plan.Plan, assign func(domain.StepID) domain.AgentID) Plan {
	out := Plan{Layers: make([]Layer, 0, len(p.Layers))}
	for _, l := range p.Layers {
		layer := Layer{ID: l.ID, Name: string(l.ID), Steps: make([]Step, 0, len(l.Steps))}
		for _, s := range l.Steps {
			st := Step{ID: s.ID, Category: Category(s.Category.String())}
			if assign != nil {
				st.Agent = assign(s.ID)
			}
			layer.Steps = append(layer.Steps, st)
		}
		out.Layers = append(out.Layers, layer)
	}
	return out
}

// FromProgress lays the world out from the plan a PlanReady event
// carries, every step's agent assigned.
func FromProgress(layers []domain.LayerProgress) Plan {
	out := Plan{Layers: make([]Layer, 0, len(layers))}
	for _, l := range layers {
		layer := Layer{ID: l.Layer, Name: string(l.Layer), Steps: make([]Step, 0, len(l.Steps))}
		for _, s := range l.Steps {
			layer.Steps = append(layer.Steps, Step{ID: s.Step, Category: Category(s.Category), Agent: s.Agent})
		}
		out.Layers = append(out.Layers, layer)
	}
	return out
}

// categories returns the layer's distinct categories in step order.
func (l Layer) categories() []Category {
	var out []Category
	seen := map[Category]bool{}
	for _, s := range l.Steps {
		if s.Category != "" && !seen[s.Category] {
			seen[s.Category] = true
			out = append(out, s.Category)
		}
	}
	return out
}
