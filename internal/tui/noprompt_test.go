package tui

import (
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func TestNoPromptBanner(t *testing.T) {
	m := testModel(t, fullTurn())
	info := m.info
	info.NoPrompt = true
	m.Update(InfoMsg(info))
	lines := strings.Split(screen(m), "\n")
	golden.Assert(t, "no_prompt_banner", strings.Join(lines[len(lines)-3:], "\n"))
	if !strings.Contains(screen(m), info.Model+" has no system prompt") {
		t.Fatal("the banner names the model")
	}
	info.NoPrompt = false
	m.Update(InfoMsg(info))
	if strings.Contains(screen(m), "has no system prompt") {
		t.Fatal("the banner goes once a prompt is set or the warning dismissed")
	}
}
