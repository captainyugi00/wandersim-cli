package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// ProcessID names one command an agent started.
type ProcessID string

// ProcessState is where a command an agent started stands.
type ProcessState uint8

// Process states.
const (
	// ProcessRunning has not exited yet.
	ProcessRunning ProcessState = iota
	// ProcessDone exited with status 0.
	ProcessDone
	// ProcessFailed exited with another status, or could not start.
	ProcessFailed
	// ProcessKilled was stopped: by the user, a timeout or its agent's
	// end.
	ProcessKilled
)

var processStates = enum.New[ProcessState]("process state", "running", "done", "failed", "killed")

func (s ProcessState) String() string                { return processStates.Name(s) }
func (s ProcessState) Valid() bool                   { return processStates.Valid(s) }
func (s ProcessState) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *ProcessState) UnmarshalText(b []byte) error { return processStates.Unmarshal(s, b) }

// Ended reports whether the process has exited.
func (s ProcessState) Ended() bool { return s != ProcessRunning }
