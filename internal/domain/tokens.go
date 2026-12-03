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
	n := utf8.RuneCountInString(s)
	return int64((n + charsPerToken - 1) / charsPerToken)
}
