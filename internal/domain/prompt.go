package domain

import (
	"strings"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// PromptName names a system prompt in the user's library. It is also the
// prompt's file name, so it is a single word of letters, digits, dashes,
// underscores and dots.
type PromptName string

// Valid reports whether n can name a prompt: non-empty, safe as a file
// name, and not starting with a dot.
func (n PromptName) Valid() bool {
	if n == "" || strings.HasPrefix(string(n), ".") {
		return false
	}
	for _, r := range n {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.", r) {
			return false
		}
	}
	return true
}

// PromptScope is where a prompt lives. A project prompt wins over a user
// prompt of the same name.
type PromptScope uint8

// Prompt scopes, lowest precedence first.
const (
	ScopeUser PromptScope = iota
	ScopeProject
)

var promptScopes = enum.New[PromptScope]("prompt scope", "user", "project")

func (s PromptScope) String() string                { return promptScopes.Name(s) }
func (s PromptScope) Valid() bool                   { return promptScopes.Valid(s) }
func (s PromptScope) MarshalText() ([]byte, error)  { return []byte(s.String()), nil }
func (s *PromptScope) UnmarshalText(b []byte) error { return promptScopes.Unmarshal(s, b) }
func PromptScopes() []PromptScope                   { return promptScopes.All() }

// Prompt is a system prompt the user wrote.
type Prompt struct {
	Name        PromptName
	Description string
	// Body is the prompt text, sent as the user wrote it.
	Body  string
	Scope PromptScope
	// Path is the file the prompt was read from, for editing.
	Path string
}
