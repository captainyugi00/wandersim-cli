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
)

var stopReasons = enum.New[StopReason]("stop reason", "end", "tool_use", "max_tokens", "cancelled")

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
