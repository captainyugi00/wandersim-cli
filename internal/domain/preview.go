package domain

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Preview shows the call's arguments on one line of at most n runes:
// the values of a flat object in key order, or the raw JSON.
func (c ToolCall) Preview(n int) string {
	var obj map[string]any
	if json.Unmarshal(c.Args, &obj) != nil {
		return TruncateRunes(string(c.Args), n)
	}
	keys := slices.Sorted(maps.Keys(obj))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprint(obj[key]))
	}
	return TruncateRunes(strings.Join(parts, " "), n)
}

// TruncateRunes cuts s to at most n runes.
func TruncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
