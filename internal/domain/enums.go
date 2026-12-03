package domain

// Role is the author of a message.
type Role uint8

// Roles.
const (
	RoleSystem Role = iota
	RoleUser
	RoleAssistant
	RoleTool
)

var roles = newEnum[Role]("role", "system", "user", "assistant", "tool")

func (r Role) String() string                { return roles.name(r) }
func (r Role) Valid() bool                   { return roles.valid(r) }
func (r Role) MarshalText() ([]byte, error)  { return []byte(r.String()), nil }
func (r *Role) UnmarshalText(b []byte) error { return roles.unmarshal(r, b) }
func ParseRole(s string) (Role, error)       { return roles.parse(s) }

// Effort is how hard the model reasons before answering.
type Effort uint8

// Effort levels, lowest to highest.
const (
	EffortLow Effort = iota
	EffortMedium
	EffortHigh
	EffortMax
)

var efforts = newEnum[Effort]("effort", "low", "medium", "high", "max")

func (e Effort) String() string                { return efforts.name(e) }
func (e Effort) Valid() bool                   { return efforts.valid(e) }
func (e Effort) MarshalText() ([]byte, error)  { return []byte(e.String()), nil }
func (e *Effort) UnmarshalText(b []byte) error { return efforts.unmarshal(e, b) }
func ParseEffort(s string) (Effort, error)     { return efforts.parse(s) }
func Efforts() []Effort                        { return efforts.all() }

// ModelTag classifies a model the way the wandersim catalogue does.
type ModelTag uint8

// Model tags.
const (
	TagAbliterated ModelTag = iota
	TagUncensored
	TagPromo
)

var modelTags = newEnum[ModelTag]("model tag", "abliterated", "uncensored", "promo")

func (t ModelTag) String() string                { return modelTags.name(t) }
func (t ModelTag) Valid() bool                   { return modelTags.valid(t) }
func (t ModelTag) MarshalText() ([]byte, error)  { return []byte(t.String()), nil }
func (t *ModelTag) UnmarshalText(b []byte) error { return modelTags.unmarshal(t, b) }
func ParseModelTag(s string) (ModelTag, error)   { return modelTags.parse(s) }

// StopReason says why a model stream ended.
type StopReason uint8

// Stop reasons.
const (
	StopEnd StopReason = iota
	StopToolUse
	StopMaxTokens
	StopCancelled
)

var stopReasons = newEnum[StopReason]("stop reason", "end", "tool_use", "max_tokens", "cancelled")

func (s StopReason) String() string                { return stopReasons.name(s) }
func (s StopReason) Valid() bool                   { return stopReasons.valid(s) }
func (s StopReason) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *StopReason) UnmarshalText(b []byte) error { return stopReasons.unmarshal(s, b) }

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

var agentStatuses = newEnum[AgentStatus]("agent status",
	"idle", "thinking", "working", "talking", "verifying", "done", "failed")

func (s AgentStatus) String() string               { return agentStatuses.name(s) }
func (s AgentStatus) Valid() bool                  { return agentStatuses.valid(s) }
func (s AgentStatus) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
func (s *AgentStatus) UnmarshalText(b []byte) error {
	return agentStatuses.unmarshal(s, b)
}

// Terminal reports whether no further transitions follow.
func (s AgentStatus) Terminal() bool { return s == AgentDone || s == AgentFailed }
