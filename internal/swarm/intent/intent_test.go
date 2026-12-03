package intent

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/fstest"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestShippedLexiconAgainstDefaultThreshold(t *testing.T) {
	lex, err := LoadLexicon(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	d := Detector{Classifier: lex, Threshold: float64(config.Defaults().Swarm.IntentThreshold)}
	for text, want := range map[string]bool{
		"hello":                         false,
		"what does this package do?":    false,
		"write a poem":                  false,
		"add a test":                    false,
		"Refactor the session package":  true,
		"fix the bug in the parser":     true,
		"implement /export":             true,
		"please FIX, then fix, the bug": true,
	} {
		got, score, err := d.Agentic(context.Background(), text)
		if err != nil || got != want {
			t.Errorf("%q: agentic %v (score %.2f, %v), want %v", text, got, score, err, want)
		}
	}
}

func TestNoisyOr(t *testing.T) {
	lex := Lexicon{Words: map[string]float64{"a": 0.5, "b": 0.5}}
	for text, want := range map[string]float64{"": 0, "a": 0.5, "a a": 0.5, "a b": 0.75, "x": 0} {
		got, _ := lex.Classify(context.Background(), text)
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%q scores %g, want %g", text, got, want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := lex.Classify(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if _, _, err := (Detector{Classifier: lex}).Agentic(ctx, "a"); err == nil {
		t.Fatal("detector ignored the classifier's error")
	}
}

func TestLoadLexiconRejects(t *testing.T) {
	for name, data := range map[string]string{
		"weight": `{"words": {"fix": 1.5}}`,
		"field":  `{"words": {}, "extra": true}`,
	} {
		if _, err := LoadLexicon(fstest.MapFS{LexiconFile: {Data: []byte(data)}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
