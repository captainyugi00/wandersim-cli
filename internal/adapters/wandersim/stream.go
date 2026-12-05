package wandersim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/sse"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// doneSentinel is the data of the event that ends an OpenAI stream.
const doneSentinel = "[DONE]"

// fallbackCallID names a tool call the API sent without an id, by its
// index in the answer.
const fallbackCallID = "call_%d"

// finish_reason values.
const (
	finishStop          = "stop"
	finishLength        = "length"
	finishToolCalls     = "tool_calls"
	finishFunctionCall  = "function_call"
	finishContentFilter = "content_filter"
)

// streamChunk is one streamed event (OpenAI chat.completion.chunk), or
// an error event.
type streamChunk struct {
	Choices []struct {
		Delta        streamDelta `json:"delta"`
		FinishReason *string     `json:"finish_reason"`
	} `json:"choices"`
	Usage *usage    `json:"usage"`
	Error *apiError `json:"error"`
}

type streamDelta struct {
	Content          string          `json:"content"`
	ReasoningContent string          `json:"reasoning_content"`
	ToolCalls        []toolCallDelta `json:"tool_calls"`
}

// toolCallDelta is a fragment of a tool call: the first for an index
// carries its id and name, the rest pieces of its arguments.
type toolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// usage is the API's token count. completion_tokens includes the
// reasoning tokens, as in the OpenAI format.
type usage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// max returns the field-wise maximum of two reports.
func (u usage) max(o usage) usage {
	u.PromptTokens = max(u.PromptTokens, o.PromptTokens)
	u.CompletionTokens = max(u.CompletionTokens, o.CompletionTokens)
	u.PromptTokensDetails.CachedTokens = max(u.PromptTokensDetails.CachedTokens, o.PromptTokensDetails.CachedTokens)
	u.CompletionTokensDetails.ReasoningTokens = max(u.CompletionTokensDetails.ReasoningTokens, o.CompletionTokensDetails.ReasoningTokens)
	return u
}

// toDomain maps the count onto domain.Usage, where output and thinking
// are disjoint and both priced at the output rate: reasoning tokens are
// taken out of completion_tokens so they are not counted twice. A
// reasoning count above the completion count means the API reported
// them apart, so nothing is taken out.
func (u usage) toDomain() domain.Usage {
	out, think := u.CompletionTokens, u.CompletionTokensDetails.ReasoningTokens
	if think <= out {
		out -= think
	}
	return domain.Usage{
		InputTokens: u.PromptTokens, CachedInputTokens: min(u.PromptTokensDetails.CachedTokens, u.PromptTokens),
		OutputTokens: out, ThinkingTokens: think,
	}
}

// Stream runs one chat completion and streams it as chunks.
func (p *Provider) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		body, err := p.body(req)
		if err != nil {
			yield(nil, err)
			return
		}
		// Ending the iterator cancels the request even if the transport
		// is still reading, and the body is closed on every path.
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		resp, err := p.request(ctx, http.MethodPost, pathChat, body, typeEventStream)
		if err != nil {
			yield(nil, forModel(err, req.Model))
			return
		}
		defer resp.Body.Close()
		d := decoder{yield: yield, status: resp.Status, req: req}
		d.run(sse.NewReader(resp.Body, p.opts.MaxEvent))
	}
}

// decoder folds the event stream into chunks.
type decoder struct {
	yield  func(domain.Chunk, error) bool
	status int
	req    domain.Request

	calls    []*pendingCall
	finish   string
	finished bool
	// usage is the total emitted so far; nil until the API reports one.
	usage *domain.Usage
	// seen folds every usage report the API sent.
	seen usage
	// called counts the tool calls emitted.
	called int
	// text and thinking estimate usage when the API reports none.
	text, thinking int64
}

// pendingCall is a tool call being assembled from its deltas.
type pendingCall struct {
	index int
	id    string
	name  string
	args  strings.Builder
}

// run reads events until [DONE], an error or the consumer stops.
func (d *decoder) run(r *sse.Reader) {
	for {
		ev, err := r.Next()
		switch {
		case errors.Is(err, io.EOF):
			if d.finished {
				d.end()
			} else {
				d.yield(nil, ErrTruncated)
			}
			return
		case err != nil:
			d.yield(nil, err)
			return
		}
		data := strings.TrimSpace(ev.Data)
		if data == doneSentinel {
			d.end()
			return
		}
		if data == "" {
			continue
		}
		if !d.event(data) {
			return
		}
	}
}

// event handles one data payload; false stops the stream.
func (d *decoder) event(data string) bool {
	var c streamChunk
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		d.yield(nil, fmt.Errorf("%w: event: %w", ErrProtocol, err))
		return false
	}
	if c.Error != nil {
		d.yield(nil, forModel(c.Error.toDomain(d.status), d.req.Model))
		return false
	}
	for _, ch := range c.Choices {
		if !d.delta(ch.Delta) {
			return false
		}
		if ch.FinishReason != nil && *ch.FinishReason != "" {
			d.finish, d.finished = *ch.FinishReason, true
			if !d.flushCalls() {
				return false
			}
		}
	}
	if c.Usage != nil {
		return d.report(*c.Usage)
	}
	return true
}

// report folds one usage report in. Reports in a stream are running
// totals, not increments, and the API may repeat one: wandersim sends
// the final count on the last content chunk and again on a trailing
// chunk with no choices, the second without the token details. Each
// field keeps the largest value seen, and only the growth since the
// last report is emitted, so the Accumulator's sum is the true total
// however many reports arrive.
func (d *decoder) report(u usage) bool {
	d.seen = d.seen.max(u)
	total := d.seen.toDomain()
	var before domain.Usage
	if d.usage != nil {
		before = *d.usage
	}
	d.usage = &total
	grown := growth(before, total)
	if grown == (domain.Usage{}) {
		return true
	}
	return d.yield(domain.UsageChunk{Usage: grown}, nil)
}

// growth is how much each field rose from before to after. A field that
// fell, which happens when a later report splits reasoning out of the
// completion count, contributes nothing rather than a negative count.
func growth(before, after domain.Usage) domain.Usage {
	return domain.Usage{
		InputTokens:       max(after.InputTokens-before.InputTokens, 0),
		CachedInputTokens: max(after.CachedInputTokens-before.CachedInputTokens, 0),
		OutputTokens:      max(after.OutputTokens-before.OutputTokens, 0),
		ThinkingTokens:    max(after.ThinkingTokens-before.ThinkingTokens, 0),
	}
}

// delta forwards reasoning and text as they arrive and buffers tool
// call fragments.
func (d *decoder) delta(delta streamDelta) bool {
	if s := delta.ReasoningContent; s != "" {
		d.thinking += domain.EstimateTokens(s)
		if !d.yield(domain.ThinkingDelta{Text: s}, nil) {
			return false
		}
	}
	if s := delta.Content; s != "" {
		d.text += domain.EstimateTokens(s)
		if !d.yield(domain.TextDelta{Text: s}, nil) {
			return false
		}
	}
	for _, tc := range delta.ToolCalls {
		c := d.call(tc.Index)
		if tc.ID != "" {
			c.id = tc.ID
		}
		if tc.Function.Name != "" {
			c.name += tc.Function.Name
		}
		c.args.WriteString(tc.Function.Arguments)
	}
	return true
}

// call returns the call being assembled at index.
func (d *decoder) call(index int) *pendingCall {
	if i := slices.IndexFunc(d.calls, func(c *pendingCall) bool { return c.index == index }); i >= 0 {
		return d.calls[i]
	}
	c := &pendingCall{index: index}
	d.calls = append(d.calls, c)
	return c
}

// flushCalls emits every assembled tool call, in index order.
func (d *decoder) flushCalls() bool {
	slices.SortFunc(d.calls, func(a, b *pendingCall) int { return a.index - b.index })
	calls := d.calls
	d.calls = nil
	for _, c := range calls {
		args := json.RawMessage(c.args.String())
		if len(args) == 0 {
			args = json.RawMessage(emptyArgs)
		}
		if !json.Valid(args) {
			d.yield(nil, fmt.Errorf("%w: tool call %q has invalid arguments", ErrProtocol, c.name))
			return false
		}
		d.text += domain.EstimateTokens(string(args))
		id := c.id
		if id == "" { // the call's result must name it
			id = fmt.Sprintf(fallbackCallID, c.index)
		}
		call := domain.ToolCall{ID: domain.ToolCallID(id), Name: domain.ToolName(c.name), Args: args}
		d.called++
		if !d.yield(domain.ToolCallChunk{Call: call}, nil) {
			return false
		}
	}
	return true
}

// end emits calls still pending, an estimated usage when the API sent
// none, and the done chunk.
func (d *decoder) end() {
	if !d.flushCalls() {
		return
	}
	if d.usage == nil {
		u := domain.Usage{InputTokens: d.req.Footprint().Total(), OutputTokens: d.text, ThinkingTokens: d.thinking}
		if !d.yield(domain.UsageChunk{Usage: u}, nil) {
			return
		}
	}
	reason := stopReason(d.finish)
	if d.called > 0 && reason == domain.StopEnd {
		reason = domain.StopToolUse // some models say "stop" after calling tools
	}
	d.yield(domain.DoneChunk{Reason: reason}, nil)
}

// stopReason maps finish_reason. A stream that ends without one ended
// normally.
func stopReason(finish string) domain.StopReason {
	switch finish {
	case finishLength:
		return domain.StopMaxTokens
	case finishToolCalls, finishFunctionCall:
		return domain.StopToolUse
	case finishContentFilter:
		return domain.StopFiltered
	case finishStop:
		return domain.StopEnd
	default:
		return domain.StopEnd
	}
}
