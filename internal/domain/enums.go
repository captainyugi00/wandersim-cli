package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// Role is the author of a message.
type Role uint8

// Roles.
const (
	RoleSystem Role = iota
	RoleUser
	RoleAssistant
	RoleTool
)

var roles = enum.New[Role]("role", "system", "user", "assistant", "tool")

func (r Role) String() string                { return roles.Name(r) }
func (r Role) Valid() bool                   { return roles.Valid(r) }
func (r Role) MarshalText() ([]byte, error)  { return []byte(r.String()), nil }
func (r *Role) UnmarshalText(b []byte) error { return roles.Unmarshal(r, b) }
func ParseRole(s string) (Role, error)       { return roles.Parse(s) }

// Effort is how hard the model reasons before answering.
type Effort uint8

// Effort levels, lowest to highest.
const (
	EffortLow Effort = iota
	EffortMedium
	EffortHigh
	EffortMax
)

var efforts = enum.New[Effort]("effort", "low", "medium", "high", "max")

func (e Effort) String() string                { return efforts.Name(e) }
func (e Effort) Valid() bool                   { return efforts.Valid(e) }
func (e Effort) MarshalText() ([]byte, error)  { return []byte(e.String()), nil }
func (e *Effort) UnmarshalText(b []byte) error { return efforts.Unmarshal(e, b) }
func ParseEffort(s string) (Effort, error)     { return efforts.Parse(s) }
func Efforts() []Effort                        { return efforts.All() }

// ModelTag classifies a model the way the wandersim catalogue does.
type ModelTag uint8

// Model tags.
const (
	TagAbliterated ModelTag = iota
	TagUncensored
	TagPromo
)

var modelTags = enum.New[ModelTag]("model tag", "abliterated", "uncensored", "promo")

func (t ModelTag) String() string                { return modelTags.Name(t) }
func (t ModelTag) Valid() bool                   { return modelTags.Valid(t) }
func (t ModelTag) MarshalText() ([]byte, error)  { return []byte(t.String()), nil }
func (t *ModelTag) UnmarshalText(b []byte) error { return modelTags.Unmarshal(t, b) }
func ParseModelTag(s string) (ModelTag, error)   { return modelTags.Parse(s) }

// StopReason says why a model stream ended.
type StopReason uint8

// Stop reasons.
const (
	StopEnd StopReason = iota
	StopToolUse
	StopMaxTokens
	StopCancelled
	// StopFiltered: the provider withheld the rest of the answer (a
	// content filter).
	StopFiltered
)

var stopReasons = enum.New[StopReason]("stop reason", "end", "tool_use", "max_tokens", "cancelled", "filtered")

func (s StopReason) String() string                { return stopReasons.Name(s) }
func (s StopReason) Valid() bool                   { return stopReasons.Valid(s) }
func (s StopReason) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *StopReason) UnmarshalText(b []byte) error { return stopReasons.Unmarshal(s, b) }

// AgentStatus is the lifecycle state of one agent; the UI and the swarm
// world animate from it.
type AgentStatus uint8

// Agent statuses.
const (
	AgentIdle AgentStatus = iota
	AgentThinking
	AgentWorking
	AgentTalking
	AgentVerifying
	AgentDone
	AgentFailed
)

var agentStatuses = enum.New[AgentStatus]("agent status",
	"idle", "thinking", "working", "talking", "verifying", "done", "failed")

func (s AgentStatus) String() string               { return agentStatuses.Name(s) }
func (s AgentStatus) Valid() bool                  { return agentStatuses.Valid(s) }
func (s AgentStatus) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
func (s *AgentStatus) UnmarshalText(b []byte) error {
	return agentStatuses.Unmarshal(s, b)
}

// Terminal reports whether no further transitions follow.
func (s AgentStatus) Terminal() bool { return s == AgentDone || s == AgentFailed }

// ToolEffect is what a tool can do to the user's machine. Permission
// rules ask before effects the user has not allowed.
type ToolEffect uint8

// Tool effects, least to most reach.
const (
	EffectRead ToolEffect = iota
	EffectWrite
	EffectExec
	EffectNet
)

var toolEffects = enum.New[ToolEffect]("tool effect", "read", "write", "exec", "net")

func (e ToolEffect) String() string                { return toolEffects.Name(e) }
func (e ToolEffect) Valid() bool                   { return toolEffects.Valid(e) }
func (e ToolEffect) MarshalText() ([]byte, error)  { return []byte(e.String()), nil }
func (e *ToolEffect) UnmarshalText(b []byte) error { return toolEffects.Unmarshal(e, b) }
func ParseToolEffect(s string) (ToolEffect, error) { return toolEffects.Parse(s) }

// Decision answers a permission request.
type Decision uint8

// Decisions.
const (
	AllowOnce Decision = iota
	AllowAlways
	Deny
)

var decisions = enum.New[Decision]("decision", "allow_once", "allow_always", "deny")

func (d Decision) String() string                { return decisions.Name(d) }
func (d Decision) Valid() bool                   { return decisions.Valid(d) }
func (d Decision) MarshalText() ([]byte, error)  { return []byte(d.String()), nil }
func (d *Decision) UnmarshalText(b []byte) error { return decisions.Unmarshal(d, b) }
func Decisions() []Decision                      { return decisions.All() }

// Allowed reports whether the decision lets the call run.
func (d Decision) Allowed() bool { return d == AllowOnce || d == AllowAlways }

// DecisionSource says who decided a permission request.
type DecisionSource uint8

// Decision sources.
const (
	// ByRule: a configured allow or deny rule, or an effect that never asks.
	ByRule DecisionSource = iota
	// ByGrant: an "always" answer given earlier in the session.
	ByGrant
	// ByUser: the user answered a prompt.
	ByUser
)

var decisionSources = enum.New[DecisionSource]("decision source", "rule", "grant", "user")

func (s DecisionSource) String() string { return decisionSources.Name(s) }

// WorktreeStatus is the lifecycle state of an agent's git worktree.
type WorktreeStatus uint8

// Worktree statuses.
const (
	// WorktreeActive: its agent is working in it.
	WorktreeActive WorktreeStatus = iota
	// WorktreeFinished: its agent is done; it was kept for review.
	WorktreeFinished
	// WorktreeRemoved: deleted from disk.
	WorktreeRemoved
	// WorktreeOrphaned: left behind by a session that did not clean up.
	WorktreeOrphaned
	// WorktreeFailed: a git operation on it failed.
	WorktreeFailed
)

var worktreeStatuses = enum.New[WorktreeStatus]("worktree status",
	"active", "finished", "removed", "orphaned", "failed")

func (s WorktreeStatus) String() string               { return worktreeStatuses.Name(s) }
func (s WorktreeStatus) Valid() bool                  { return worktreeStatuses.Valid(s) }
func (s WorktreeStatus) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
func (s *WorktreeStatus) UnmarshalText(b []byte) error {
	return worktreeStatuses.Unmarshal(s, b)
}

// Mark flags a message that changes what the model sees: a boundary in
// the append-only transcript.
type Mark uint8

// Marks.
const (
	MarkNone Mark = iota
	// MarkClear starts a fresh context: nothing before it is sent.
	MarkClear
	// MarkCompact replaces everything before it with its text, a summary.
	MarkCompact
	// MarkRewind returns the context to what it was just before the
	// message it targets.
	MarkRewind
)

var marks = enum.New[Mark]("mark", "none", "clear", "compact", "rewind")

func (m Mark) String() string                { return marks.Name(m) }
func (m Mark) MarshalText() ([]byte, error)  { return []byte(m.String()), nil }
func (m *Mark) UnmarshalText(b []byte) error { return marks.Unmarshal(m, b) }

// Liveness is how recently a tracked agent showed signs of life.
type Liveness uint8

// Liveness states, in the order an agent that hangs passes through them.
const (
	// Live: the agent beat within the stale timeout.
	Live Liveness = iota
	// Stale: silent past the stale timeout; its next beat makes it live.
	Stale
	// Reaped: silent past the reap timeout too; its context was cancelled
	// and its resources released.
	Reaped
)

var livenesses = enum.New[Liveness]("liveness", "live", "stale", "reaped")

func (l Liveness) String() string                { return livenesses.Name(l) }
func (l Liveness) Valid() bool                   { return livenesses.Valid(l) }
func (l Liveness) MarshalText() ([]byte, error)  { return []byte(l.String()), nil }
func (l *Liveness) UnmarshalText(b []byte) error { return livenesses.Unmarshal(l, b) }

// RunStatus is where a swarm run stands.
type RunStatus uint8

// Run statuses, in the order a run passes through them.
const (
	// RunPlanning: accepted, setting up (worktrees) before its plan runs.
	RunPlanning RunStatus = iota
	// RunRunning: its agents are working.
	RunRunning
	// RunVerifying: every active agent is running its checks.
	RunVerifying
	// RunDone: every layer passed.
	RunDone
	// RunPartial: it ran to the end, but some steps failed or were
	// skipped while others passed (swarm.on_step_failure continue).
	RunPartial
	// RunFailed: no step passed, a layer halted, or the run could not
	// start.
	RunFailed
	// RunCancelled: stopped by the user or the shell.
	RunCancelled
)

var runStatuses = enum.New[RunStatus]("run status",
	"planning", "running", "verifying", "done", "partial", "failed", "cancelled")

func (s RunStatus) String() string                { return runStatuses.Name(s) }
func (s RunStatus) Valid() bool                   { return runStatuses.Valid(s) }
func (s RunStatus) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *RunStatus) UnmarshalText(b []byte) error { return runStatuses.Unmarshal(s, b) }

// RunStatuses lists every run status in order.
func RunStatuses() []RunStatus { return runStatuses.All() }

// Terminal reports whether the run has ended.
func (s RunStatus) Terminal() bool { return s >= RunDone }
