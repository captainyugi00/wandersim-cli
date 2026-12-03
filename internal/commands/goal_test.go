package commands

import (
	"context"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

type goalKeeper struct{ goal string }

func (g *goalKeeper) Goal() string { return g.goal }

func (g *goalKeeper) SetGoal(_ context.Context, goal string) error {
	g.goal = goal
	return nil
}

func TestGoal(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	g := &goalKeeper{}
	s, err := NewSet(subset(cat, GoalName), Goal(g))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		in, goal, says string
		tone           kit.Tone
	}{
		{"/goal", "", "no goal", kit.ToneMuted},
		{"/goal  ship the   auth refactor ", "ship the auth refactor", "ship the auth refactor", kit.ToneSuccess},
		{"/goal", "ship the auth refactor", "ship the auth refactor", kit.ToneMuted},
		{"/goal clear", "", "cleared", kit.ToneMuted},
	}
	for _, tt := range tests {
		n, ok := mustRun(t, s, tt.in).(Notice)
		if !ok || g.goal != tt.goal || n.Tone != tt.tone || !strings.Contains(n.Text, tt.says) {
			t.Errorf("%q: %+v goal %q", tt.in, n, g.goal)
		}
	}
}
