package tools

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
)

// The spawn tools let the model start other agents: a planned swarm, or
// one sub-agent with no planning. The model decides when; the Spawner
// (the swarm router) plans, asks the user when swarm.ask_first is set
// and starts the plan. The main agent's runs go on beside the
// conversation: the tool returns once the run has started, and the
// report arrives as a message when it ends; wait_run waits for one on
// purpose. A step agent allowed to spawn follows its run to the end.

// Names of the tools that start other agents and wait for them.
const (
	SwarmTool   domain.ToolName = "swarm"
	AgentTool   domain.ToolName = "agent"
	WaitRunTool domain.ToolName = "wait_run"
)

// Spawning reports whether name starts other agents or waits for them.
// Step agents see these only while swarm.nesting allows them a level
// more.
func Spawning(name domain.ToolName) bool {
	return name == SwarmTool || name == AgentTool || name == WaitRunTool
}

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
	// Single runs one agent on Task with no planning, as Category,
	// changing only Scope.
	Single   bool
	Category string
	Scope    []string
}

// WaitRequest is a wait on a run the caller started.
type WaitRequest struct {
	Caller domain.AgentID
	// Call is the tool call, so the turn shows the run on its line.
	Call domain.ToolCallID
	// Run is the run to wait for; empty is the caller's newest run
	// whose report has not reached it yet.
	Run domain.RunID
	// Timeout bounds the wait; 0 is the configured one.
	Timeout time.Duration
}

// Spawner starts what the spawn tools ask for and returns what the
// model reads: a started run's id, label and plan, or a followed run's
// report. Wait blocks on a run until it ends, the timeout passes or the
// user speaks. A refusal (nesting, limits, a declined card) is an error
// or a report saying so, never a crash.
type Spawner interface {
	Spawn(ctx context.Context, r SpawnRequest) (string, error)
	Wait(ctx context.Context, r WaitRequest) (string, error)
}

// Spawn returns the swarm, agent and wait_run tools over s.
func Spawn(s Spawner) []Tool {
	return []Tool{
		callTool[swarmArgs]{SwarmTool, func(ctx context.Context, c Call, a swarmArgs) (string, error) {
			if a.Task == "" {
				return "", errMissing("task")
			}
			return s.Spawn(ctx, SpawnRequest{Caller: c.Agent, Call: c.ID, Task: a.Task, Agents: max(a.Agents, 0)})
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
			})
		}},
		callTool[waitArgs]{WaitRunTool, func(ctx context.Context, c Call, a waitArgs) (string, error) {
			return s.Wait(ctx, WaitRequest{
				Caller: c.Agent, Call: c.ID, Run: domain.RunID(a.Run), Timeout: time.Duration(max(a.Seconds, 0)) * time.Second,
			})
		}},
	}
}

type swarmArgs struct {
	Task   string `json:"task"`
	Agents int    `json:"agents"`
}

type agentArgs struct {
	Brief    string   `json:"brief"`
	Category string   `json:"category"`
	Scope    []string `json:"scope"`
}

type waitArgs struct {
	Run     string `json:"run"`
	Seconds int    `json:"seconds"`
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
