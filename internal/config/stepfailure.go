package config

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// StepFailure says what a swarm run does when one of its steps fails
// for good (swarm.on_step_failure).
type StepFailure uint8

// Step failure modes.
const (
	// StepFailureContinue lets the failed step's siblings finish, skips
	// the steps that depend on it, and runs the independent rest: the
	// run ends partial when some steps passed.
	StepFailureContinue StepFailure = iota
	// StepFailureHalt cancels the failed step's layer and starts no
	// later layer.
	StepFailureHalt
)

var stepFailures = enum.New[StepFailure]("step failure mode", "continue", "halt")

// StepFailures lists every step failure mode, for /config.
func StepFailures() []StepFailure { return stepFailures.All() }

func (s StepFailure) String() string                { return stepFailures.Name(s) }
func (s StepFailure) Valid() bool                   { return stepFailures.Valid(s) }
func (s StepFailure) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *StepFailure) UnmarshalText(b []byte) error { return stepFailures.Unmarshal(s, b) }
