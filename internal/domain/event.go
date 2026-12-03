package domain

import "time"

// Meta is carried by every event.
type Meta struct {
	At      time.Time
	Session SessionID
	Agent   AgentID
}

// Event is something that happened in the runtime, published on the bus
// and rendered by the UI. Sealed sum type.
type Event interface {
	EventMeta() Meta
	isEvent()
}

// AgentStatusChanged reports a lifecycle transition.
type AgentStatusChanged struct {
	Meta
	Status AgentStatus
	Note   string
}

// AgentStreamed carries one chunk an agent received.
type AgentStreamed struct {
	Meta
	Chunk Chunk
}

// AgentSaid is a message one agent addressed to another (handoffs,
// verification verdicts); the swarm world shows it as a speech bubble.
type AgentSaid struct {
	Meta
	To   AgentID
	Text string
}

// ToolStarted reports a tool call beginning.
type ToolStarted struct {
	Meta
	Call ToolCall
}

// ToolFinished reports a tool call ending.
type ToolFinished struct {
	Meta
	Result ToolResult
	Took   time.Duration
}

// LayerChanged reports a swarm layer's progress.
type LayerChanged struct {
	Meta
	Layer  LayerID
	Status AgentStatus
	Done   int
	Total  int
}

// UsageRecorded reports tokens spent by an agent.
type UsageRecorded struct {
	Meta
	Usage Usage
	Cost  Micros
}

func (m Meta) EventMeta() Meta { return m }

func (AgentStatusChanged) isEvent() {}
func (AgentStreamed) isEvent()      {}
func (AgentSaid) isEvent()          {}
func (ToolStarted) isEvent()        {}
func (ToolFinished) isEvent()       {}
func (LayerChanged) isEvent()       {}
func (UsageRecorded) isEvent()      {}

// FileWritten reports a file an agent created or changed through the
// file broker. Live diff tracking and checkpoints listen for it.
type FileWritten struct {
	Meta
	Path    string
	Bytes   int
	Created bool
}

func (FileWritten) isEvent() {}

// FileRemoved reports a file removed through the file broker, as when a
// rewind takes back a file an agent created.
type FileRemoved struct {
	Meta
	Path string
}

func (FileRemoved) isEvent() {}

// PermissionDecided records a permission decision on a tool call: by a
// configured rule, a grant from earlier in the session, or the user.
type PermissionDecided struct {
	Meta
	Call     ToolCall
	Decision Decision
	Source   DecisionSource
}

func (PermissionDecided) isEvent() {}

// AgentLivenessChanged reports an agent going stale, recovering, or
// being reaped by the liveness tracker. Silent is how long it had been
// quiet when the change happened.
type AgentLivenessChanged struct {
	Meta
	Liveness Liveness
	Silent   time.Duration
}

func (AgentLivenessChanged) isEvent() {}

// AgentProgressed is an agent's own report of how far it has got: Done
// of Total units of work, with a short note.
type AgentProgressed struct {
	Meta
	Done  int
	Total int
	Note  string
}

func (AgentProgressed) isEvent() {}

// WorktreeChanged reports a worktree created, finished, removed or
// failed. Meta.Agent is the worktree's owner. Branch is the agent's
// branch, Base the commit it started from, Path its directory.
type WorktreeChanged struct {
	Meta
	Worktree WorktreeID
	Branch   string
	Base     string
	Path     string
	Status   WorktreeStatus
}

func (WorktreeChanged) isEvent() {}

// PlanReady announces a swarm's plan just before it runs: every layer
// and every step with the agent assigned to it, so views (the world)
// can lay out rooms and desks up front.
type PlanReady struct {
	Meta
	Task   string
	Layers []LayerProgress
}

func (PlanReady) isEvent() {}

// LayerProgress is one layer of a swarm plan and where it stands.
type LayerProgress struct {
	Layer  LayerID
	Status AgentStatus
	Done   int
	Total  int
	Steps  []StepProgress
}

// StepProgress is one step of a swarm plan and its agent.
type StepProgress struct {
	Step  StepID
	Agent AgentID
	// Category is the step's kind of work (explore, implement, ...).
	Category string
	Brief    string
	Status   AgentStatus
	// Note is the agent's latest status note or verdict.
	Note string
}
