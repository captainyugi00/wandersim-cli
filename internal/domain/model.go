package domain

import "slices"

// Pricing is the per-million-token price of a model.
type Pricing struct {
	InputPerM Micros `json:"input_per_m"`
	// CachedInputPerM prices prompt tokens served from the provider's
	// cache; zero means the model has no cached rate and they cost
	// InputPerM.
	CachedInputPerM Micros `json:"cached_input_per_m,omitempty"`
	OutputPerM      Micros `json:"output_per_m"`
	// ListInputPerM and ListOutputPerM hold the undiscounted prices while a
	// promo runs; zero otherwise.
	ListInputPerM  Micros `json:"list_input_per_m,omitempty"`
	ListOutputPerM Micros `json:"list_output_per_m,omitempty"`
}

// CachedRate is the per-million price of cached prompt tokens.
func (p Pricing) CachedRate() Micros {
	if p.CachedInputPerM > 0 {
		return p.CachedInputPerM
	}
	return p.InputPerM
}

// Discounted reports whether a promo price is in effect.
func (p Pricing) Discounted() bool { return p.ListInputPerM > 0 || p.ListOutputPerM > 0 }

// Model is one entry of the model catalogue.
type Model struct {
	ID            ModelID    `json:"id"`
	Family        string     `json:"family"`
	Tags          []ModelTag `json:"tags"`
	Pricing       Pricing    `json:"pricing"`
	ContextTokens int64      `json:"context_tokens"`
	Thinking      bool       `json:"thinking"`
	// Vision reports that the model reads images as well as text.
	Vision bool `json:"vision,omitempty"`
}

// Has reports whether the model carries tag.
func (m Model) Has(tag ModelTag) bool { return slices.Contains(m.Tags, tag) }

// Cost prices a usage record at this model's rates.
func (m Model) Cost(u Usage) Micros {
	return CostOf(u.InputTokens-u.CachedInputTokens, m.Pricing.InputPerM) +
		CostOf(u.CachedInputTokens, m.Pricing.CachedRate()) +
		CostOf(u.OutputTokens+u.ThinkingTokens, m.Pricing.OutputPerM)
}
