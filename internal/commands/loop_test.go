package commands

import (
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

func TestLoopParsing(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	lim := LoopLimits{MinInterval: 10 * time.Second, SelfPacedGap: 30 * time.Second, MaxRuns: 5}
	s, err := NewSet(subset(cat, LoopName), LoopCmd(lim))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		in   string
		want Outcome
	}{
		{"/loop 5m check the build", Loop{Prompt: "check the build", Every: 5 * time.Minute, Gap: 30 * time.Second, MaxRuns: 5}},
		{"/loop check the build", Loop{Prompt: "check the build", Gap: 30 * time.Second, MaxRuns: 5}},
		{"/loop 1h30m triage", Loop{Prompt: "triage", Every: 90 * time.Minute, Gap: 30 * time.Second, MaxRuns: 5}},
		{"/loop 5 more tests", Loop{Prompt: "5 more tests", Gap: 30 * time.Second, MaxRuns: 5}},
		{"/loop stop", LoopStop{}},
	}
	for _, tt := range tests {
		if got := mustRun(t, s, tt.in); got != tt.want {
			t.Errorf("%s = %+v, want %+v", tt.in, got, tt.want)
		}
	}
	for _, in := range []string{"/loop 5m", "/loop 2s too fast"} {
		if n, ok := mustRun(t, s, in).(Notice); !ok || n.Tone != kit.ToneDanger {
			t.Errorf("%s is refused: %+v", in, n)
		}
	}
}
