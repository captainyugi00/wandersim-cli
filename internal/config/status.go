package config

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// StatusItem is one piece of the status bar or the mode line.
type StatusItem uint8

// Status bar items.
const (
	// StatusModel is the session's model.
	StatusModel StatusItem = iota
	// StatusProvider says whether the real API or the mock answers.
	StatusProvider
	// StatusKey is the API key's state, redacted.
	StatusKey
	// StatusEffort is the reasoning effort.
	StatusEffort
	// StatusPermissions is which tool effects ask first.
	StatusPermissions
	// StatusTheme is the theme in use.
	StatusTheme
	// StatusWorkspace is the workspace directory's name.
	StatusWorkspace
	// StatusBranch is the workspace's git branch.
	StatusBranch
	// StatusContext is how full the context window is.
	StatusContext
	// StatusCost is the session's cost so far.
	StatusCost
	// StatusTokens is the session's token count.
	StatusTokens
	// StatusQueue is how many messages wait for the running answer.
	StatusQueue
	// StatusSwarms, StatusAgents and StatusCommands count what runs.
	StatusSwarms
	StatusAgents
	StatusCommands
)

var statusItems = enum.New[StatusItem]("status item",
	"model", "provider", "key", "effort", "permissions", "theme", "workspace", "branch",
	"context", "cost", "tokens", "queue", "swarms", "agents", "commands")

func (s StatusItem) String() string                { return statusItems.Name(s) }
func (s StatusItem) Valid() bool                   { return statusItems.Valid(s) }
func (s StatusItem) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *StatusItem) UnmarshalText(b []byte) error { return statusItems.Unmarshal(s, b) }

// StatusSlot places one item on the status bar. Slots show in the order
// they are listed; when the terminal is too narrow for all of them, the
// slot with the highest Priority number goes first.
type StatusSlot struct {
	Item     StatusItem `json:"item"`
	Priority int        `json:"priority"`
}

// barsApart checks that no item shows on both the status bar and the
// mode line.
func (v *validator) barsApart(path string, bar, mode []StatusSlot) {
	on := map[StatusItem]bool{}
	for _, s := range bar {
		on[s.Item] = true
	}
	for _, s := range mode {
		if on[s.Item] {
			v.fail(path, "%s is on the status bar too", s.Item)
		}
	}
}

// statusBar checks that every slot names a different item.
func (v *validator) statusBar(path string, slots []StatusSlot) {
	seen := map[StatusItem]bool{}
	for _, s := range slots {
		if seen[s.Item] {
			v.fail(path, "%s is listed twice", s.Item)
		}
		seen[s.Item] = true
		if s.Priority < 0 {
			v.fail(path, "%s has a negative priority", s.Item)
		}
	}
}
