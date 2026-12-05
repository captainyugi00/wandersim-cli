package domain

import "context"

// CancelCause is why a context was cancelled, set with
// context.WithCancelCause so reports and the UI can say "cancelled by
// the user" instead of "context canceled". It matches context.Canceled
// under errors.Is, so code that checks for a cancellation still sees
// one.
type CancelCause string

func (c CancelCause) Error() string { return string(c) }

// Is reports a cause as a context.Canceled.
func (c CancelCause) Is(target error) bool { return target == context.Canceled }

// Cancellation causes.
const (
	// ErrInterrupted: the user stopped the turn (esc).
	ErrInterrupted CancelCause = "cancelled by the user"
	// ErrTurnEnded: the turn that followed the work ended first.
	ErrTurnEnded CancelCause = "the turn ended"
	// ErrShutdown: the shell closed.
	ErrShutdown CancelCause = "the shell closed"
	// ErrStepFailed: a sibling step failed and swarm.on_step_failure is
	// halt.
	ErrStepFailed CancelCause = "another step in this layer failed"
)
