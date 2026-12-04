package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// ToolCall is a model's request to run a tool.
type ToolCall struct {
	ID   ToolCallID      `json:"id"`
	Name ToolName        `json:"name"`
	Args json.RawMessage `json:"args"`
}

// ToolResult is the outcome of a tool call fed back to the model.
type ToolResult struct {
	CallID  ToolCallID `json:"call_id"`
	Content string     `json:"content"`
	IsError bool       `json:"is_error,omitempty"`
	// Output describes a command's output, for views; the model sees
	// Content only. Nil for tools that do not run commands.
	Output *CommandOutput `json:"output,omitempty"`
}

// CommandOutput describes the command output at the start of a tool
// result's Content: how many bytes of it the command wrote, which of
// them went to stderr, and the exit status. What follows the output in
// Content is the tool's own note, such as why the command failed.
type CommandOutput struct {
	// Len is how many bytes of Content are the command's output.
	Len int `json:"len"`
	// Stderr are the byte ranges of the output written to stderr, in
	// order.
	Stderr []Span `json:"stderr,omitempty"`
	// Exit is the exit status; -1 when there is none.
	Exit int `json:"exit"`
}

// Span is the byte range [From, To) of a text.
type Span struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// ToolSpec describes a tool offered to the model.
type ToolSpec struct {
	Name        ToolName        `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
	// Effect decides whether calling the tool needs the user's consent.
	// It is not sent to the model.
	Effect ToolEffect `json:"-"`
	// PerSite marks a browser tool: the user is asked per site it acts
	// on, not per tool.
	PerSite bool `json:"-"`
}

// Message is one transcript entry. Exactly the fields relevant to its role
// are set: text and thinking for assistants, tool calls for assistants
// that use tools, a tool result for tool messages.
type Message struct {
	ID         MessageID   `json:"id"`
	Role       Role        `json:"role"`
	At         time.Time   `json:"at"`
	Text       string      `json:"text,omitempty"`
	Thinking   string      `json:"thinking,omitempty"`
	ToolCalls  []ToolCall  `json:"tool_calls,omitempty"`
	ToolResult *ToolResult `json:"tool_result,omitempty"`
	Usage      Usage       `json:"usage,omitzero"`
	// Mark makes the message a context boundary.
	Mark Mark `json:"mark,omitzero"`
	// Target is the message a rewind boundary returns to.
	Target MessageID `json:"target,omitempty"`
}

// Context returns the part of a transcript the model sees, reading its
// boundaries in order. A clear boundary drops everything before it and
// itself. A compact boundary stays, its summary standing in for what came
// before. A rewind boundary returns to the context just before its
// target, as if nothing after the target had happened.
func Context(msgs []Message) []Message {
	var cur []Message
	for i, m := range msgs {
		switch m.Mark {
		case MarkClear:
			cur = nil
		case MarkCompact:
			cur = []Message{m}
		case MarkRewind:
			if j := slices.IndexFunc(msgs[:i], func(x Message) bool { return x.ID == m.Target }); j >= 0 {
				cur = slices.Clip(Context(msgs[:j]))
			}
		case MarkNone:
			cur = append(cur, m)
		}
	}
	return cur
}

// Request is everything a provider needs for one model call. When the
// last message is an assistant message, the provider continues that
// message instead of starting a new one; stream resumption relies on it.
type Request struct {
	Model    ModelID    `json:"model"`
	System   string     `json:"system,omitempty"`
	Messages []Message  `json:"messages"`
	Tools    []ToolSpec `json:"tools,omitempty"`
	Effort   Effort     `json:"effort"`
}

// Accumulator folds a chunk stream into a Message. It is the one place
// stream deltas become transcript entries.
type Accumulator struct {
	text, thinking strings.Builder
	calls          []ToolCall
	usage          Usage
	stop           StopReason
}

// Add folds one chunk in.
func (a *Accumulator) Add(c Chunk) {
	switch c := c.(type) {
	case TextDelta:
		a.text.WriteString(c.Text)
	case ThinkingDelta:
		a.thinking.WriteString(c.Text)
	case ToolCallChunk:
		a.calls = append(a.calls, c.Call)
	case UsageChunk:
		a.usage = a.usage.Add(c.Usage)
	case DoneChunk:
		a.stop = c.Reason
	}
}

// Stop returns the stop reason seen, StopEnd by default.
func (a *Accumulator) Stop() StopReason { return a.stop }

// Message returns the assistant message built so far.
func (a *Accumulator) Message(id MessageID, at time.Time) Message {
	return Message{
		ID: id, Role: RoleAssistant, At: at,
		Text: a.text.String(), Thinking: a.thinking.String(),
		ToolCalls: a.calls, Usage: a.usage,
	}
}
