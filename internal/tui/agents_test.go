package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

func TestAgentsKeyOpensThePanel(t *testing.T) {
	cat := commands.Catalogue{commands.AgentsName: {Description: "agents"}}
	set, err := commands.NewSet(cat, commands.Func{N: commands.AgentsName, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
		return commands.Open{View: &listView{}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	m.editor.SetValue("draft")
	press(m, "ctrl+a")
	if m.panel == nil || !strings.Contains(screen(m), "pick one") {
		t.Fatalf("ctrl+a opens /agents:\n%s", screen(m))
	}
	if m.editor.Value() != "draft" || strings.Contains(screen(m), "/agents") {
		t.Fatal("the shortcut keeps the draft and echoes no command")
	}
}

func TestAgentsKeyWithoutCommands(t *testing.T) {
	m := testModel(t, fullTurn())
	m.opts.Commands = nil
	if cmd := m.openCommand(commands.AgentsName); cmd != nil || m.panel != nil {
		t.Fatal("no commands: nothing opens")
	}
}
