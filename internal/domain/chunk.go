package domain

import "time"

// Chunk is one piece of a streamed model response. It is a sealed sum
// type: only this package can add variants.
type Chunk interface{ isChunk() }

// TextDelta is visible answer text.
type TextDelta struct{ Text string }

// ThinkingDelta is reasoning text, shown only when the user asks.
type ThinkingDelta struct{ Text string }

// ToolCallChunk is a complete tool call.
type ToolCallChunk struct{ Call ToolCall }

// UsageChunk reports token usage, possibly incrementally.
type UsageChunk struct{ Usage Usage }

// ToolResultChunk reports a tool call's outcome inside an agent's
// stream, so views can settle the call's card. The Accumulator ignores
// it: results are transcript messages of their own.
type ToolResultChunk struct{ Result ToolResult }

// ToolOutputChunk is output a running tool wrote, such as a command's,
// streamed into its agent's turn so views can show it as it comes.
// Display only: the Accumulator ignores it, and the tool's result holds
// the whole output.
type ToolOutputChunk struct {
	Call ToolCallID
	Text string
	// Stderr marks output written to the error stream.
	Stderr bool
}

// Compacted reports that a summary replaced the context: estimated
// context tokens before and after, and whether the threshold triggered
// it rather than the user.
type Compacted struct {
	Before int64
	After  int64
	Auto   bool
}

// DoneChunk ends the stream.
type DoneChunk struct{ Reason StopReason }

// Reconnecting says the stream broke and will be retried after Delay.
// It is for display (a dim "reconnecting" state); the Accumulator
// ignores it.
type Reconnecting struct {
	Attempt int
	// Max caps the attempts; 0 when only time bounds them.
	Max    int
	Delay  time.Duration
	Reason string
	// Upstream says the model server is overloaded or unreachable (429,
	// 502, 503), rather than the connection failing.
	Upstream bool
}

// Resumed says a retried stream picked up where the broken one stopped;
// Overlap counts the repeated characters dropped. Display only.
type Resumed struct {
	Attempt int
	Overlap int
}

func (TextDelta) isChunk()       {}
func (Compacted) isChunk()       {}
func (ThinkingDelta) isChunk()   {}
func (ToolCallChunk) isChunk()   {}
func (UsageChunk) isChunk()      {}
func (DoneChunk) isChunk()       {}
func (Reconnecting) isChunk()    {}
func (ToolResultChunk) isChunk() {}
func (ToolOutputChunk) isChunk() {}
func (Resumed) isChunk()         {}

// SwarmProgress is a running swarm's state, for display: every layer of
// its plan and every step's agent. Each one replaces the last; the
// Accumulator ignores it.
type SwarmProgress struct {
	// Call is the swarm or agent tool call that started the run, so
	// the turn shows the run on that call's line.
	Call ToolCallID
	// Label is the run's short label.
	Label  string
	Layers []LayerProgress
}

func (SwarmProgress) isChunk() {}

// RunReported says a run the agent started without following it has
// ended and its report joins the conversation now, for display: the
// transcript keeps the run's outcome where it arrived. The Accumulator
// ignores it.
type RunReported struct {
	Run     RunID
	Label   string
	Status  RunStatus
	Summary string
}

func (RunReported) isChunk() {}
