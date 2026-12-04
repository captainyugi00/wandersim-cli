package runs

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
)

// LabelFile holds the rules that name runs, relative to the asset root.
const LabelFile = "runs.json"

// Labels derive a run's short human name from its prompt: its first
// Words meaningful words (Skip lists the ones that are not), lowercased
// and cut to Runes. A prompt with no meaningful word is named Fallback.
// Duplicate formats a label already in use, with its count.
type Labels struct {
	Words     int      `json:"words"`
	Runes     int      `json:"runes"`
	Fallback  string   `json:"fallback"`
	Duplicate string   `json:"duplicate"`
	Skip      []string `json:"skip"`

	skip map[string]bool
}

// ErrLabels is returned when the label rules are incomplete.
var ErrLabels = errors.New("runs: " + LabelFile + " needs positive words and runes, a fallback and a duplicate format")

// LoadLabels reads the label rules.
func LoadLabels(fsys fs.FS) (Labels, error) {
	var l Labels
	if err := assets.Decode(fsys, LabelFile, &l); err != nil {
		return Labels{}, fmt.Errorf("runs: %w", err)
	}
	if l.Words <= 0 || l.Runes <= 0 || l.Fallback == "" || l.Duplicate == "" {
		return Labels{}, ErrLabels
	}
	l.skip = make(map[string]bool, len(l.Skip))
	for _, w := range l.Skip {
		l.skip[strings.ToLower(w)] = true
	}
	return l, nil
}

// Label names a run of task.
func (l Labels) Label(task string) string {
	words := strings.FieldsFunc(strings.ToLower(task), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '-' && r != '_' && r != '.'
	})
	picked := make([]string, 0, l.Words)
	for _, w := range words {
		w = strings.Trim(w, "'-_.")
		if w == "" || l.skip[w] {
			continue
		}
		picked = append(picked, w)
		if len(picked) == l.Words {
			break
		}
	}
	if len(picked) == 0 {
		return l.Fallback
	}
	label := strings.Join(picked, " ")
	if r := []rune(label); len(r) > l.Runes {
		label = strings.TrimSpace(string(r[:l.Runes]))
	}
	return label
}

// unique returns label, or its Duplicate form when taken says it is
// in use.
func (l Labels) unique(label string, taken func(string) bool) string {
	if !taken(label) {
		return label
	}
	for n := 2; ; n++ {
		if c := fmt.Sprintf(l.Duplicate, label, n); !taken(c) {
			return c
		}
	}
}
