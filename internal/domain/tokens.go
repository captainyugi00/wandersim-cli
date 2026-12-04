package domain

import "unicode/utf8"

// charsPerToken is the usual ratio of characters to tokens for English
// text and code under BPE tokenizers. It is a property of tokenizers,
// not a preference, so it is not configuration.
const charsPerToken = 4

// EstimateTokens approximates how many tokens s costs, for budgeting
// and for providers that report no usage. Real usage from the provider
// always wins over this estimate.
func EstimateTokens(s string) int64 {
	return EstimateRunes(utf8.RuneCountInString(s))
}

// EstimateRunes approximates how many tokens n characters cost, for
// text counted as it streams.
func EstimateRunes(n int) int64 {
	return int64((n + charsPerToken - 1) / charsPerToken)
}

// Tokens estimates what the message costs in context.
func (m Message) Tokens() int64 {
	n := EstimateTokens(m.Text)
	for _, c := range m.ToolCalls {
		n += EstimateTokens(string(c.Name)) + EstimateTokens(string(c.Args))
	}
	if m.ToolResult != nil {
		n += EstimateTokens(m.ToolResult.Content)
	}
	return n
}

// Tokens estimates what offering the tool costs in context.
func (t ToolSpec) Tokens() int64 {
	return EstimateTokens(string(t.Name)) + EstimateTokens(t.Description) + EstimateTokens(string(t.Schema))
}

// Footprint is a request's estimated context use, by part.
type Footprint struct {
	System   int64
	Tools    int64
	Messages int64
}

// Total is the whole footprint.
func (f Footprint) Total() int64 { return f.System + f.Tools + f.Messages }

// Footprint estimates the request's context use.
func (r Request) Footprint() Footprint {
	f := Footprint{System: EstimateTokens(r.System)}
	for _, t := range r.Tools {
		f.Tools += t.Tokens()
	}
	for _, m := range r.Messages {
		f.Messages += m.Tokens()
	}
	return f
}
