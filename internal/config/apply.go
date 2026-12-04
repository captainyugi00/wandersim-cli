package config

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// ApplyMode says what happens to a finished swarm run's branch when the
// caller followed the run (swarm.apply).
type ApplyMode uint8

// Apply modes.
const (
	// ApplyAsk offers the next step inline: apply now, review in /diff,
	// or keep the branch.
	ApplyAsk ApplyMode = iota
	// ApplyAuto merges the branch into the workspace when every verifier
	// passed and the working tree is clean; otherwise it asks.
	ApplyAuto
	// ApplyNever keeps the branch; /merge applies it.
	ApplyNever
)

var applyModes = enum.New[ApplyMode]("apply mode", "ask", "auto", "never")

// ApplyModes lists every apply mode, for /config.
func ApplyModes() []ApplyMode { return applyModes.All() }

func (a ApplyMode) String() string                { return applyModes.Name(a) }
func (a ApplyMode) Valid() bool                   { return applyModes.Valid(a) }
func (a ApplyMode) MarshalText() ([]byte, error)  { return []byte(a.String()), nil }
func (a *ApplyMode) UnmarshalText(b []byte) error { return applyModes.Unmarshal(a, b) }
