package domain

// Usage counts tokens for one call or, summed, for a session.
type Usage struct {
	InputTokens int64 `json:"input_tokens"`
	// CachedInputTokens is the part of InputTokens served from the
	// provider's prompt cache.
	CachedInputTokens int64 `json:"cached_input_tokens,omitempty"`
	OutputTokens      int64 `json:"output_tokens"`
	ThinkingTokens    int64 `json:"thinking_tokens"`
}

// Add returns the field-wise sum.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		InputTokens:       u.InputTokens + o.InputTokens,
		CachedInputTokens: u.CachedInputTokens + o.CachedInputTokens,
		OutputTokens:      u.OutputTokens + o.OutputTokens,
		ThinkingTokens:    u.ThinkingTokens + o.ThinkingTokens,
	}
}

// Total is every token counted.
func (u Usage) Total() int64 { return u.InputTokens + u.OutputTokens + u.ThinkingTokens }
