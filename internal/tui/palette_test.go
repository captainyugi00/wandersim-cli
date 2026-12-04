package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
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

// catalogueModel is a shell with every command of the shipped
// catalogue registered, each answering with a notice.
func catalogueModel(t *testing.T) *Model {
	t.Helper()
	cat, err := commands.LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	cmds := make([]commands.Command, 0, len(cat))
	for name := range cat {
		cmds = append(cmds, commands.Func{N: name, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
			return commands.Notice{Text: "ran " + string(name)}
		}})
	}
	set, err := commands.NewSet(cat, cmds...)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	return m
}

// selectedCommand is the command on the palette's selection bar, read
// from the screen.
func selectedCommand(t *testing.T, m *Model) string {
	t.Helper()
	sel := m.opts.Kit.Glyphs().Select
	for _, l := range strings.Split(screen(m), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), sel+" "+commands.Prefix); ok {
			return strings.Fields(rest)[0]
		}
	}
	t.Fatalf("no command selected on screen:\n%s", screen(m))
	return ""
}

func TestPaletteReachesEveryCommandByArrows(t *testing.T) {
	m := catalogueModel(t)
	specs := m.opts.Commands.Specs()
	if len(specs) <= m.opts.UI.PaletteRows {
		t.Fatalf("the catalogue (%d) must outgrow the palette (%d) for this test to mean anything", len(specs), m.opts.UI.PaletteRows)
	}
	typeText(m, "/")
	seen := map[string]bool{}
	for range specs {
		seen[selectedCommand(t, m)] = true
		press(m, "down")
	}
	for _, s := range specs {
		if !seen[string(s.Name)] {
			t.Errorf("/%s cannot be reached with the down arrow", s.Name)
		}
	}
	if m.palette.sel != 0 {
		t.Fatalf("down past the last command wraps to the first, sel = %d", m.palette.sel)
	}
	press(m, "up")
	if got, want := selectedCommand(t, m), string(m.paletteHits()[len(specs)-1].Spec.Name); got != want {
		t.Fatalf("up from the first shows the last: %s, want %s", got, want)
	}
}

func TestPaletteScrollGoldens(t *testing.T) {
	m := catalogueModel(t)
	typeText(m, "/")
	golden.Assert(t, "palette_window_top", screen(m))
	press(m, "down", "down", "down", "down", "down", "down", "down", "down", "down", "down")
	golden.Assert(t, "palette_window_scrolled", screen(m))
	press(m, "end")
	golden.Assert(t, "palette_window_bottom", screen(m))
}

func TestPalettePagesAndWheel(t *testing.T) {
	m := catalogueModel(t)
	rows, n := m.opts.UI.PaletteRows, len(m.opts.Commands.Specs())
	typeText(m, "/")
	press(m, "pgdown")
	if m.palette.sel != rows {
		t.Fatalf("page down moves a page: sel = %d", m.palette.sel)
	}
	press(m, "end")
	if m.palette.sel != n-1 {
		t.Fatalf("end selects the last: sel = %d", m.palette.sel)
	}
	press(m, "pgdown")
	if m.palette.sel != n-1 {
		t.Fatal("page down stops at the end")
	}
	press(m, "pgup")
	if m.palette.sel != n-1-rows {
		t.Fatalf("page up moves a page: sel = %d", m.palette.sel)
	}
	press(m, "home")
	if m.palette.sel != 0 || m.editor.Value() != commands.Prefix {
		t.Fatalf("home selects the first and leaves the prompt: sel = %d, %q", m.palette.sel, m.editor.Value())
	}
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, m.opts.Text.PaletteTitle) {
			row = i + 1
		}
	}
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown, Y: row}))
	if m.palette.sel != m.opts.UI.ScrollStep {
		t.Fatalf("the wheel over the palette moves its cursor: sel = %d", m.palette.sel)
	}
	if !strings.Contains(screen(m), fmt.Sprintf("%d/%d", m.palette.sel+1, n)) {
		t.Fatalf("the palette shows where the cursor is:\n%s", screen(m))
	}
	m.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelUp, Y: 0}))
	if m.palette.sel != m.opts.UI.ScrollStep {
		t.Fatal("the wheel elsewhere leaves the palette alone")
	}
}

func TestPaletteClickInScrolledWindow(t *testing.T) {
	m := catalogueModel(t)
	typeText(m, "/")
	press(m, "end")
	hits := m.paletteHits()
	last := commands.Prefix + selectedCommand(t, m)
	want := string(hits[len(hits)-2].Spec.Name)
	row := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), m.opts.Kit.Glyphs().Select+" "+last) {
			row = i - 1 // the command above the last
		}
	}
	drive(m, func() tea.Msg { return tea.MouseClickMsg(tea.Mouse{X: 4, Y: row}) })
	if !strings.Contains(screen(m), "ran "+want) && m.editor.Value() != commands.Prefix+want+" " {
		t.Fatalf("a click in a scrolled window picks the command under it (/%s):\n%s", want, screen(m))
	}
}
