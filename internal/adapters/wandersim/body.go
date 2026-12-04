package wandersim

import (
	"encoding/json"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Chat Completions vocabulary.
const (
	roleSystem    = "system"
	roleUser      = "user"
	roleAssistant = "assistant"
	roleTool      = "tool"
	typeFunction  = "function"
)

// emptySchema is the parameters of a tool that declares none: the API
// requires an object schema.
var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// chatRequest is the POST /chat/completions body.
type chatRequest struct {
	Model         domain.ModelID `json:"model"`
	Messages      []chatMessage  `json:"messages"`
	Tools         []chatTool     `json:"tools,omitempty"`
	MaxTokens     int            `json:"max_tokens,omitempty"`
	Stream        bool           `json:"stream"`
	StreamOptions streamOptions  `json:"stream_options"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// chatMessage is one message. Content is null only for an assistant
// message that only calls tools.
type chatMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       domain.ToolCallID `json:"id"`
	Type     string            `json:"type"`
	Function chatFunctionCall  `json:"function"`
}

// chatFunctionCall carries the arguments as a JSON-encoded string, as
// the format requires.
type chatFunctionCall struct {
	Name      domain.ToolName `json:"name"`
	Arguments string          `json:"arguments"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        domain.ToolName `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

// emptyArgs is what a tool call without arguments sends.
const emptyArgs = "{}"

// body encodes req as a streaming chat request.
//
// Continuation: when req ends with an assistant message (a stream that
// broke mid-answer, resumed by mw/resilience), that partial answer is
// sent as the last message, so the model continues it rather than
// starting again. Its thinking is not sent: reasoning is output, never
// input, and some models refuse it in the prompt. Whatever the model
// repeats of the partial answer is trimmed by the resilience overlap
// guard.
func (p *Provider) body(req domain.Request) ([]byte, error) {
	out := chatRequest{
		Model: req.Model, MaxTokens: p.opts.MaxTokens, Stream: true,
		StreamOptions: streamOptions{IncludeUsage: true},
		Messages:      make([]chatMessage, 0, len(req.Messages)+1),
	}
	if req.System != "" {
		out.Messages = append(out.Messages, chatMessage{Role: roleSystem, Content: &req.System})
	}
	for _, m := range req.Messages {
		out.Messages = append(out.Messages, message(m))
	}
	for _, t := range req.Tools {
		params := t.Schema
		if len(params) == 0 {
			params = emptySchema
		}
		out.Tools = append(out.Tools, chatTool{Type: typeFunction, Function: chatFunction{
			Name: t.Name, Description: t.Description, Parameters: params,
		}})
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return p.withEffort(raw, req.Effort)
}

// message maps one transcript message.
func message(m domain.Message) chatMessage {
	text := m.Text
	switch m.Role {
	case domain.RoleSystem:
		return chatMessage{Role: roleSystem, Content: &text}
	case domain.RoleUser:
		return chatMessage{Role: roleUser, Content: &text}
	case domain.RoleTool:
		out := chatMessage{Role: roleTool, Content: &text}
		if r := m.ToolResult; r != nil {
			out.ToolCallID, out.Content = string(r.CallID), &r.Content
		}
		return out
	case domain.RoleAssistant:
		out := chatMessage{Role: roleAssistant}
		if text != "" || len(m.ToolCalls) == 0 {
			out.Content = &text
		}
		for _, c := range m.ToolCalls {
			args := string(c.Args)
			if args == "" {
				args = emptyArgs
			}
			out.ToolCalls = append(out.ToolCalls, chatToolCall{
				ID: c.ID, Type: typeFunction, Function: chatFunctionCall{Name: c.Name, Arguments: args},
			})
		}
		return out
	default:
		return chatMessage{Role: roleUser, Content: &text}
	}
}

// withEffort sets the configured effort field, if any, on the encoded
// body. The API documents no effort field yet, so by default nothing is
// added and the body is returned as is.
func (p *Provider) withEffort(raw []byte, effort domain.Effort) ([]byte, error) {
	val, ok := p.opts.EffortValues[effort]
	if p.opts.EffortField == "" || !ok {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	fields[p.opts.EffortField] = val
	return json.Marshal(fields)
}
