package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// busyInfo is a session with everything the bar can show.
func busyInfo() InfoMsg {
	return InfoMsg{
		Model: "glm-5.3-abliterated", Session: "refactor session", Effort: domain.EffortHigh,
		Usage: domain.Usage{InputTokens: 12_000, OutputTokens: 345}, Cost: 4_210, Context: 0.42,
		Backend: BackendAPI, Key: domain.APIKey("ws_live_0123456789abcd"),
		Asks:  []domain.ToolEffect{domain.EffectWrite, domain.EffectExec, domain.EffectNet},
		Theme: "forest", Workspace: "wandersim-cli", Branch: "feat/174-status-bar",
		Swarms: 1, Agents: 12, Commands: 3,
	}
}

func TestStatusBarWidths(t *testing.T) {
	m := testModel(t, nil)
	m.Update(busyInfo())
	m.queue.items = []string{"next", "after"}
	var b strings.Builder
	for _, w := range []int{200, 120, 80, 64, 40, 24} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: testHeight})
		line := m.status()
		if kit.Width(line) > w {
			t.Fatalf("%d: the bar is %d wide", w, kit.Width(line))
		}
		fmt.Fprintf(&b, "%3d |%s|\n", w, ansi.Strip(line))
	}
	golden.Assert(t, "status_bar_widths", b.String())
	if s := b.String(); strings.Contains(s, "0123456789") || !strings.Contains(s, "key ws_…abcd") {
		t.Fatalf("the key shows redacted only:\n%s", s)
	}
}

func TestStatusBarDropsByPriority(t *testing.T) {
	m := testModel(t, nil)
	m.Update(busyInfo())
	m.queue.items = []string{"next", "after"}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: testHeight})
	s := ansi.Strip(m.status())
	if !strings.Contains(s, "ctx 42%") || !strings.Contains(s, "2 queued") || strings.Contains(s, "theme") {
		t.Fatalf("narrow bars keep the most important items: %q", s)
	}
	m.opts.UI.StatusBar = m.opts.UI.StatusBar[:0]
	if s := strings.TrimSpace(ansi.Strip(m.status())); s != m.opts.Text.Brand {
		t.Fatalf("no items: only the brand: %q", s)
	}
}

func TestStatusBarHidesWhatIsUnknown(t *testing.T) {
	m := testModel(t, nil)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: testHeight})
	m.Update(InfoMsg{Model: "m", Asks: []domain.ToolEffect{}})
	s := ansi.Strip(m.status() + "\n" + m.modeLine())
	for _, gone := range []string{"queued", "swarms", "agents", "cmds", "git:", "theme"} {
		if strings.Contains(s, gone) {
			t.Fatalf("%s shows only when there is one: %q", gone, s)
		}
	}
	if !strings.Contains(s, "asks nothing") || !strings.Contains(s, "no key") || !strings.Contains(s, "api") {
		t.Fatalf("permissions, key and provider always show: %q", s)
	}
	if strings.Count(s, "asks") != 1 {
		t.Fatalf("permissions show on the mode line only: %q", s)
	}
}

func TestModeLineWidths(t *testing.T) {
	m := testModel(t, nil)
	m.Update(busyInfo())
	m.opts.Dock = commandDock().addRun("r1", "rename close", 4)
	m.refreshDock()
	var b strings.Builder
	for _, w := range []int{120, 80, 64, 40, 24} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: testHeight})
		line := m.modeLine()
		if kit.Width(line) > w {
			t.Fatalf("%d: the mode line is %d wide", w, kit.Width(line))
		}
		fmt.Fprintf(&b, "%3d |%s|\n", w, ansi.Strip(line))
	}
	golden.Assert(t, "mode_line_widths", b.String())
}

func TestStatusKeyOpensDetails(t *testing.T) {
	cat := commands.Catalogue{commands.StatusName: {Description: "status"}}
	set, err := commands.NewSet(cat, commands.Func{N: commands.StatusName, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
		return commands.Open{View: &listView{}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, fullTurn())
	m.opts.Commands = set
	m.editor.SetValue("draft")
	m.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	if m.panel == nil || m.editor.Value() != "draft" {
		t.Fatalf("ctrl+s opens /status and keeps the draft:\n%s", screen(m))
	}
}
