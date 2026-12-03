package tui

import (
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func TestReplay(t *testing.T) {
	m := testModel(t, fullTurn())
	submit(m, "this goes away")
	call := domain.ToolCall{ID: "c1", Name: "read_file", Args: toolCall.Args}
	m.apply(commands.Replay{Messages: []domain.Message{
		{Role: domain.RoleUser, Text: "fix the bug"},
		{Role: domain.RoleAssistant, Thinking: "Read first.", ToolCalls: []domain.ToolCall{call}},
		{Role: domain.RoleTool, ToolResult: &domain.ToolResult{CallID: "c1", Content: "# readme"}},
		{Role: domain.RoleAssistant, Text: "Fixed the retry."},
		{Role: domain.RoleSystem, Mark: domain.MarkCompact, Text: "summary"},
		{Role: domain.RoleUser, Text: "now the docs"},
		{Role: domain.RoleSystem, Mark: domain.MarkRewind, Target: "x"},
		{Role: domain.RoleAssistant, Text: "Docs updated."},
	}})
	s := screen(m)
	if strings.Contains(s, "this goes away") {
		t.Fatalf("replay replaces the screen:\n%s", s)
	}
	golden.Assert(t, "replay", s)
}
