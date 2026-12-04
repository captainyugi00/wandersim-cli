package tools

import (
	"context"
	"fmt"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// The spawn tools let the model start other agents: a planned swarm, or
// one sub-agent with no planning. The model decides when; the Spawner
// (the swarm router) plans, asks the user when swarm.ask_first is set,
// runs the plan and returns the run's report as the tool's result.

// Names of the tools that start other agents.
const (
	SwarmTool domain.ToolName = "swarm"
	AgentTool domain.ToolName = "agent"
)

// Spawning reports whether name starts other agents. Step agents see
// these only while swarm.nesting allows them a level more.
func Spawning(name domain.ToolName) bool { return name == SwarmTool || name == AgentTool }

// SpawnRequest is a swarm or sub-agent the model asked for.
type SpawnRequest struct {
	// Caller is the asking agent; its depth bounds nesting.
	Caller domain.AgentID
	// Call is the tool call, so the turn shows the run on its line.
	Call domain.ToolCallID
	// Task is the swarm's task, or the sub-agent's brief.
	Task string
	// Agents is the swarm size asked for; 0 lets the planner decide.
	Agents int
	// Background returns at once; the report arrives as a letter.
	Background bool
	// Single runs one agent on Task with no planning, as Category,
	// changing only Scope.
	Single   bool
	Category string
	Scope    []string
}

// Spawner starts what the spawn tools ask for and returns the report
// the model reads. A refusal (nesting, limits, a declined card) is an
// error or a report saying so, never a crash.
type Spawner interface {
	Spawn(ctx context.Context, r SpawnRequest) (string, error)
}

// Spawn returns the swarm and agent tools over s.
func Spawn(s Spawner) []Tool {
	return []Tool{
		callTool[swarmArgs]{SwarmTool, func(ctx context.Context, c Call, a swarmArgs) (string, error) {
			if a.Task == "" {
				return "", errMissing("task")
			}
			return s.Spawn(ctx, SpawnRequest{
				Caller: c.Agent, Call: c.ID, Task: a.Task, Agents: max(a.Agents, 0), Background: a.Background,
			})
		}},
		callTool[agentArgs]{AgentTool, func(ctx context.Context, c Call, a agentArgs) (string, error) {
			if a.Brief == "" {
				return "", errMissing("brief")
			}
			if a.Category == "" {
				return "", errMissing("category")
			}
			return s.Spawn(ctx, SpawnRequest{
				Caller: c.Agent, Call: c.ID, Task: a.Brief, Single: true, Category: a.Category, Scope: a.Scope,
				Background: a.Background,
			})
		}},
	}
}

type swarmArgs struct {
	Task       string `json:"task"`
	Agents     int    `json:"agents"`
	Background bool   `json:"background"`
}

type agentArgs struct {
	Brief      string   `json:"brief"`
	Category   string   `json:"category"`
	Scope      []string `json:"scope"`
	Background bool     `json:"background"`
}

// Hide returns t without the tools hide names: they are not offered,
// and a call to one fails as unknown.
func Hide(t chat.Tools, hide func(domain.ToolName) bool) chat.Tools {
	specs := slices.DeleteFunc(slices.Clone(t.Specs()), func(s domain.ToolSpec) bool { return hide(s.Name) })
	return hidden{inner: t, specs: specs, hide: hide}
}

// HideWhile is Hide while active reports true. It is asked on every
// call, so the tools come back as soon as it turns false.
func HideWhile(t chat.Tools, hide func(domain.ToolName) bool, active func() bool) chat.Tools {
	return hiddenWhile{inner: t, hide: hide, active: active}
}

type hiddenWhile struct {
	inner  chat.Tools
	hide   func(domain.ToolName) bool
	active func() bool
}

func (h hiddenWhile) Specs() []domain.ToolSpec {
	if !h.active() {
		return h.inner.Specs()
	}
	return slices.DeleteFunc(slices.Clone(h.inner.Specs()), func(s domain.ToolSpec) bool { return h.hide(s.Name) })
}

func (h hiddenWhile) Run(ctx context.Context, call domain.ToolCall) domain.ToolResult {
	if h.active() && h.hide(call.Name) {
		return unknownTool(call)
	}
	return h.inner.Run(ctx, call)
}

// unknownTool is the result of a call to a hidden tool.
func unknownTool(call domain.ToolCall) domain.ToolResult {
	return domain.ToolResult{CallID: call.ID, Content: ErrUnknown.Error() + ": " + string(call.Name), IsError: true}
}

type hidden struct {
	inner chat.Tools
	specs []domain.ToolSpec
	hide  func(domain.ToolName) bool
}

func (h hidden) Specs() []domain.ToolSpec { return h.specs }

func (h hidden) Run(ctx context.Context, call domain.ToolCall) domain.ToolResult {
	if h.hide(call.Name) {
		return unknownTool(call)
	}
	return h.inner.Run(ctx, call)
}

// errMissing says a required argument is missing.
func errMissing(arg string) error { return fmt.Errorf("%w: %s is required", ErrBadArgs, arg) }
