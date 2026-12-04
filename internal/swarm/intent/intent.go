// Package intent decides when a prompt calls for agentic coding, and
// defines the consent question the shell asks before a swarm starts.
//
// A lexicon classifies prompts in every provider mode (it scores, it
// never answers): each listed word carries a weight, the evidence it
// gives that the prompt is a coding task, and the words a prompt
// contains combine as a noisy-or. A prompt
// is agentic when its score reaches the configured threshold
// (swarm.intent_threshold).
package intent

import (
	"context"
	"fmt"
	"io/fs"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// Classifier scores how likely text is an agentic coding task, from 0
// to 1.
type Classifier interface {
	Classify(ctx context.Context, text string) (float64, error)
}

// LexiconFile holds the lexicon, relative to the asset root.
const LexiconFile = "intent.json"

// Lexicon maps lowercase words to their weight, in [0, 1].
type Lexicon struct {
	Words map[string]float64 `json:"words"`
}

// ErrWeight is returned for a weight outside [0, 1].
var ErrWeight = fmt.Errorf("intent: %s: weights must be between 0 and 1", LexiconFile)

// LoadLexicon reads the lexicon.
func LoadLexicon(fsys fs.FS) (Lexicon, error) {
	var l Lexicon
	if err := assets.Decode(fsys, LexiconFile, &l); err != nil {
		return Lexicon{}, fmt.Errorf("intent: %w", err)
	}
	for w, x := range l.Words {
		if x < 0 || x > 1 {
			return Lexicon{}, fmt.Errorf("%w (%q is %g)", ErrWeight, w, x)
		}
	}
	return l, nil
}

var _ Classifier = Lexicon{}

// Classify combines the weights of the distinct lexicon words in text:
// 1 - Π(1 - w). No listed word scores 0.
func (l Lexicon) Classify(ctx context.Context, text string) (float64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	words := plan.Words(text)
	slices.Sort(words)
	miss := 1.0
	for _, w := range slices.Compact(words) {
		miss *= 1 - l.Words[w]
	}
	return 1 - miss, nil
}

// Detector applies a threshold to a classifier.
type Detector struct {
	Classifier Classifier
	// Threshold is the lowest agentic score (swarm.intent_threshold).
	Threshold float64
}

// Agentic reports whether text should go to the swarm, and its score.
func (d Detector) Agentic(ctx context.Context, text string) (bool, float64, error) {
	score, err := d.Classifier.Classify(ctx, text)
	if err != nil {
		return false, 0, err
	}
	return score >= d.Threshold, score, nil
}

// Question asks the user whether an agentic prompt runs as a swarm.
type Question struct {
	Task string
	// Score is the classifier's score for the task.
	Score float64
	// Agents is the swarm size the planner proposes.
	Agents int
}

// Answer is the user's choice. Agents is the swarm size they chose,
// any positive number, when Swarm is true.
type Answer struct {
	Swarm  bool
	Agents int
}

// Asker puts a question in front of the user and waits for the answer.
// It returns ctx's error if the turn ends first.
type Asker interface {
	Consent(ctx context.Context, q Question) (Answer, error)
}
