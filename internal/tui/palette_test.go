package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

var paletteCat = commands.Catalogue{
	"help":   {Description: "list commands, or describe one", Args: []commands.Arg{{Name: "command", Kind: commands.ArgText, Description: "the command to describe"}}},
	"effort": {Description: "set reasoning effort", Args: []commands.Arg{{Name: "level", Kind: commands.ArgChoice, Required: true, Choices: []string{"low", "medium", "high"}}}},
	"rename": {Description: "rename the session", Args: []commands.Arg{{Name: "name", Kind: commands.ArgText, Required: true}}},
	"resume": {Description: "reopen a past session"},
	"clear":  {Description: "start a fresh context"},
	"ask":    {Description: "send a prompt", Args: []commands.Arg{{Name: "text", Kind: commands.ArgText, Required: true}}},
}

func paletteModel(t *testing.T) *Model {
	t.Helper()
	notice := func(name commands.Name) commands.Command {
		return commands.Func{N: name, F: func(_ context.Context, _ commands.Spec, inv commands.Invocation) commands.Outcome {
			return commands.Notice{Text: "ran " + string(name) + " " + strings.Join(inv.Args, ","), Tone: kit.ToneSuccess}
		}}
	}
	submit := commands.Func{N: "ask", F: func(_ context.Context, _ commands.Spec, inv commands.Invocation) commands.Outcome {
		return commands.Submit{Text: inv.Args[0]}
	}}
	var set *commands.Set
	set, err := commands.NewSet(paletteCat,
		commands.Help(func() []commands.Spec { return set.Specs() }),
		notice("effort"), notice("rename"), notice("resume"), notice("clear"), submit)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	return m
}

func TestPaletteGoldens(t *testing.T) {
	m := paletteModel(t)
	typeText(m, "/")
	golden.Assert(t, "palette_open", screen(m))
	typeText(m, "re")
	press(m, "down")
	golden.Assert(t, "palette_filtered", screen(m))
	typeText(m, "zz")
	golden.Assert(t, "palette_empty", screen(m))
}

func TestPaletteKeys(t *testing.T) {
	m := paletteModel(t)
	typeText(m, "/ren")
	press(m, "tab")
	if m.editor.Value() != "/rename " {
		t.Fatalf("tab completes: %q", m.editor.Value())
	}
	if _, open := m.paletteQuery(); open {
		t.Fatal("palette closes once arguments start")
	}

	m.editor.Reset()
	typeText(m, "/eff")
	drive(m, pressCmd(m, "enter"))
	if m.editor.Value() != "/effort " {
		t.Fatalf("enter on a command with required args completes it: %q", m.editor.Value())
	}
	typeText(m, "high")
	drive(m, pressCmd(m, "enter"))
	if !strings.Contains(screen(m), "ran effort high") {
		t.Fatalf("command must run:\n%s", screen(m))
	}

	typeText(m, "/cle")
	drive(m, pressCmd(m, "enter"))
	if !strings.Contains(screen(m), "ran clear") || m.editor.Value() != "" {
		t.Fatalf("enter runs a command without args:\n%s", screen(m))
	}

	typeText(m, "/")
	press(m, "esc")
	if _, open := m.paletteQuery(); open {
		t.Fatal("esc closes the palette")
	}
	typeText(m, "h")
	if _, open := m.paletteQuery(); !open {
		t.Fatal("typing reopens it")
	}
}

func TestPaletteSelectionResetsOnQueryChange(t *testing.T) {
	m := paletteModel(t)
	typeText(m, "/")
	press(m, "down", "down")
	typeText(m, "r")
	if m.palette.sel != 0 {
		t.Fatalf("selection = %d after the query changed", m.palette.sel)
	}
	press(m, "up")
	if m.palette.sel != len(m.paletteHits())-1 {
		t.Fatal("up from the top wraps to the bottom")
	}
}

func TestCommandErrors(t *testing.T) {
	m := paletteModel(t)
	for _, in := range []string{"/effort extreme", "/nope"} {
		m.editor.SetValue(in)
		drive(m, pressCmd(m, "enter"))
	}
	s := screen(m)
	if !strings.Contains(s, "usage: /effort <level>") || !strings.Contains(s, "unknown command /nope · /help lists them") {
		t.Fatalf("errors must be worded:\n%s", s)
	}
}

func TestHelpListing(t *testing.T) {
	m := paletteModel(t)
	m.editor.SetValue("/help")
	drive(m, pressCmd(m, "enter"))
	golden.Assert(t, "help_listing", screen(m))
}

func TestCommandSubmits(t *testing.T) {
	m := paletteModel(t)
	m.editor.SetValue("/ask go")
	drive(m, pressCmd(m, "enter"))
	if !strings.Contains(screen(m), "read_file") {
		t.Fatalf("a Submit outcome must start a turn:\n%s", screen(m))
	}
}

func TestPaletteClick(t *testing.T) {
	m := paletteModel(t)
	typeText(m, "/")
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(ansi.Strip(l), "/resume") {
			row = i
		}
	}
	drive(m, func() tea.Msg { return tea.MouseClickMsg(tea.Mouse{X: 4, Y: row}) })
	if !strings.Contains(screen(m), "ran resume") {
		t.Fatalf("click must run the command:\n%s", screen(m))
	}
}
