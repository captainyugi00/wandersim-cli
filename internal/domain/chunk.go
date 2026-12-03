package domain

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

// DoneChunk ends the stream.
type DoneChunk struct{ Reason StopReason }

func (TextDelta) isChunk()     {}
func (ThinkingDelta) isChunk() {}
func (ToolCallChunk) isChunk() {}
func (UsageChunk) isChunk()    {}
func (DoneChunk) isChunk()     {}
