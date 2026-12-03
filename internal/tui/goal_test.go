package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func TestHeaderGoal(t *testing.T) {
	m := testModel(t, fullTurn())
	info := m.info
	info.Goal = "ship the auth refactor"
	m.Update(InfoMsg(info))
	header := strings.SplitN(screen(m), "\n", 2)[0]
	golden.Assert(t, "header_goal", header)

	info.Goal = "make every retry path in the sidecar observable and covered by tests"
	m.Update(InfoMsg(info))
	m.Update(tea.WindowSizeMsg{Width: 72, Height: testHeight})
	header = strings.SplitN(screen(m), "\n", 2)[0]
	golden.Assert(t, "header_goal_cut", header)
	if !strings.Contains(header, "glm-5.3-abliterated") || !strings.Contains(header, "goal:") {
		t.Fatalf("a long goal is cut, the model stays: %q", header)
	}
}
