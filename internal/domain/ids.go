package domain

// Distinct ID types so a session ID can never be passed where an agent ID
// is expected.
type (
	SessionID  string
	AgentID    string
	MessageID  string
	ToolCallID string
	ModelID    string
	LayerID    string
	StepID     string
	ToolName   string
	// TabID names a browser tab (its CDP target id).
	TabID      string
	WorktreeID string
	// RunID names one swarm run: its plan, agents and worktrees.
	RunID string
)

// ID is the constraint satisfied by every typed identifier.
type ID interface {
	~string
}

// NewID converts a raw identifier from an ID source into a typed ID.
func NewID[T ID](raw string) T { return T(raw) }
