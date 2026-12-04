package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// fakeDock is a DockSource over fixed data. It counts agent reads, to
// show the list reads only the lines it shows.
type fakeDock struct {
	runs   []DockRun
	agents map[domain.RunID][]DockAgent
	cmds   []DockCommand
	killed []domain.ProcessID
	read   int
	wake   bool
}

func (f *fakeDock) Runs() []DockRun         { return f.runs }
func (f *fakeDock) Commands() []DockCommand { return f.cmds }

func (f *fakeDock) Agents(run domain.RunID, offset, limit int) ([]DockAgent, int) {
	all := f.agents[run]
	offset = min(max(0, offset), len(all))
	end := min(len(all), offset+limit)
	f.read += end - offset
	return all[offset:end], len(all)
}

func (f *fakeDock) Wait(context.Context) bool { return f.wake }

func (f *fakeDock) Kill(id domain.ProcessID) error {
	for i, c := range f.cmds {
		if c.ID == id {
			f.killed = append(f.killed, id)
			f.cmds[i].State = domain.ProcessKilled
			return nil
		}
	}
	return errors.New("unknown")
}

// addRun lists a swarm of n agents: the first done, the second failed,
// the third stale, the rest working.
func (f *fakeDock) addRun(id domain.RunID, label string, n int) *fakeDock {
	if f.agents == nil {
		f.agents = map[domain.RunID][]DockAgent{}
	}
	f.runs = append(f.runs, DockRun{
		ID: id, Label: label, Status: domain.RunRunning,
		Agents: n, Active: max(0, n-2), Done: min(n, 1), Failed: min(max(0, n-1), 1), Stale: min(max(0, n-2), 1), Elapsed: 95 * time.Second,
	})
	roles := []string{"general-purpose", "explore", "verifier", "editor"}
	for i := range n {
		a := DockAgent{
			ID: domain.AgentID(fmt.Sprintf("%s/s%02d", id, i)), Step: domain.StepID(fmt.Sprintf("s%02d", i)),
			Layer: "L1", Role: roles[i%len(roles)], Status: domain.AgentWorking, Liveness: domain.Live,
			Activity: fmt.Sprintf("edit_file pkg%02d/a.go", i), Elapsed: time.Duration(60+i) * time.Second, Tokens: int64(1_500 * (i + 1)),
		}
		switch i {
		case 0:
			a.Status = domain.AgentDone
		case 1:
			a.Status, a.Activity = domain.AgentFailed, "tests failed"
		case 2:
			a.Liveness = domain.Stale
		}
		f.agents[id] = append(f.agents[id], a)
	}
	return f
}

// swarmDock is one swarm of n agents.
func swarmDock(n int) *fakeDock { return (&fakeDock{}).addRun("r1", "rename close", n) }

// oneAgent is a single agent at work, as in the issue's screenshot.
func oneAgent() *fakeDock {
	return &fakeDock{
		runs: []DockRun{{ID: "r1", Label: "api tests", Status: domain.RunRunning, Agents: 1, Active: 1, Elapsed: 98 * time.Second}},
		agents: map[domain.RunID][]DockAgent{"r1": {{
			ID: "r1/s00", Step: "s00", Role: "general-purpose", Status: domain.AgentWorking, Liveness: domain.Live,
			Activity: "Reading API stack construction tests", Elapsed: 98 * time.Second, Tokens: 136_700,
		}}},
	}
}

func commandDock() *fakeDock {
	return &fakeDock{cmds: []DockCommand{
		{ID: "1", Agent: "r1/s03", Command: "go test ./...", State: domain.ProcessRunning, Exit: -1, Elapsed: 130 * time.Second, Long: true, Tail: "ok pkg/a\nok pkg/b\n"},
		{ID: "2", Agent: "r1/s04", Command: "npm run dev", State: domain.ProcessRunning, Exit: -1, Elapsed: 3 * time.Minute, Long: true, Stale: true},
		{ID: "3", Agent: "main", Command: "go vet ./...", State: domain.ProcessDone, Exit: 0, Elapsed: 2 * time.Second},
		{ID: "4", Agent: "r1/s05", Command: "make lint", State: domain.ProcessFailed, Exit: 2, Elapsed: 8 * time.Second},
	}}
}

// apiInfo is a session on the real API, so the mock's marks show only
// where a case asks for them.
func apiInfo() InfoMsg {
	return InfoMsg{
		Model: "glm-5.3-abliterated", Session: "refactor session", Effort: domain.EffortMedium, Context: 0.12,
		Backend: BackendAPI, Key: domain.APIKey("ws_live_0123456789abcd"),
		Asks: []domain.ToolEffect{domain.EffectWrite, domain.EffectExec},
	}
}

func dockModel(t *testing.T, src DockSource, width, height int) *Model {
	t.Helper()
	m := testModel(t, fullTurn())
	m.Update(apiInfo())
	m.opts.Dock = src
	m.refreshDock()
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func TestDockGolden(t *testing.T) {
	cases := []struct {
		name   string
		src    func() *fakeDock
		widths []int
		h      int
		setup  func(m *Model)
	}{
		{name: "idle", src: func() *fakeDock { return &fakeDock{} }, widths: []int{40, 80, 120}, h: 16},
		{name: "one_agent", src: oneAgent, widths: []int{40, 80, 120}, h: 16},
		{name: "two_swarms_more", src: func() *fakeDock {
			return swarmDock(6).addRun("r2", "add tests", 3000)
		}, widths: []int{80, 120}, h: 24},
		{name: "commands", src: commandDock, widths: []int{80, 120}, h: 20},
		{name: "commands_tail", src: commandDock, widths: []int{80}, h: 22, setup: func(m *Model) {
			press(m, "down", "down", "enter")
		}},
		{name: "selected_agent", src: func() *fakeDock { return swarmDock(5) }, widths: []int{80}, h: 20, setup: func(m *Model) {
			press(m, "down", "down", "down")
		}},
		{name: "narrow", src: func() *fakeDock {
			f := swarmDock(4)
			f.cmds = commandDock().cmds
			return f
		}, widths: []int{32}, h: 18},
		{name: "mock", src: oneAgent, widths: []int{80}, h: 16, setup: func(m *Model) {
			info := apiInfo()
			info.Backend, info.Key = BackendMock, ""
			m.Update(info)
		}},
		{name: "nothing_asks", src: oneAgent, widths: []int{80}, h: 16, setup: func(m *Model) {
			info := apiInfo()
			info.Asks = []domain.ToolEffect{}
			m.Update(info)
		}},
	}
	for _, tc := range cases {
		for _, w := range tc.widths {
			name := fmt.Sprintf("thread_%s_%d", tc.name, w)
			t.Run(name, func(t *testing.T) {
				m := dockModel(t, tc.src(), w, tc.h)
				if tc.setup != nil {
					tc.setup(m)
					m.Update(tea.WindowSizeMsg{Width: w, Height: tc.h})
				}
				assertFits(t, m, w, tc.h)
				golden.Assert(t, name, screen(m))
			})
		}
	}
}

func TestDockIdleShowsMain(t *testing.T) {
	m := dockModel(t, &fakeDock{}, testWidth, testHeight)
	lines := m.dockLines()
	if len(lines) != 2 || !strings.Contains(lines[1], "main") {
		t.Fatalf("idle, the list is the main thread alone: %q", lines)
	}
	if !strings.Contains(screen(m), "asks write/exec (shift+tab to change)") {
		t.Fatalf("the mode line shows the permission mode:\n%s", screen(m))
	}
}

func TestDockNeverPushesThePromptOff(t *testing.T) {
	m := dockModel(t, swarmDock(3000), 60, 14)
	for _, h := range []int{14, 11, 9, 7} {
		m.Update(tea.WindowSizeMsg{Width: 60, Height: h})
		assertFits(t, m, 60, h)
		if m.transcriptHeight() < minTranscriptRows && h >= 9 {
			t.Fatalf("%d rows: the transcript keeps a row", h)
		}
		if !strings.Contains(screen(m), "ask anything") {
			t.Fatalf("%d rows: the prompt stays on screen:\n%s", h, screen(m))
		}
	}
}

func TestDockDownArrowEntersAndLeaves(t *testing.T) {
	m := dockModel(t, swarmDock(5), 80, 24)
	typeText(m, "one")
	press(m, "shift+enter")
	typeText(m, "two")
	press(m, "up")
	if m.dock.focused {
		t.Fatal("up moves in the prompt")
	}
	press(m, "down")
	if m.dock.focused {
		t.Fatal("down off a line above the last moves in the prompt")
	}
	press(m, "down")
	if !m.dock.focused || m.dock.sel != 0 {
		t.Fatalf("down on the last line enters the list at main: %v %d", m.dock.focused, m.dock.sel)
	}
	press(m, "down", "down")
	if m.dock.sel != 2 || m.row(m.dock.sel).kind != rowAgent {
		t.Fatalf("down moves through the agents: %d", m.dock.sel)
	}
	press(m, "up", "up")
	if !m.dock.focused || m.dock.sel != 0 {
		t.Fatal("up moves back to main")
	}
	press(m, "up")
	if m.dock.focused || m.editor.Value() != "one\ntwo" {
		t.Fatalf("up past main returns to the prompt: %q", m.editor.Value())
	}
	press(m, "down", "end")
	if m.dock.sel != m.rowCount()-1 {
		t.Fatal("end reaches the last thread")
	}
	press(m, "esc")
	if m.dock.focused {
		t.Fatal("esc returns to the prompt")
	}
}

func TestDockSkipsSwarmLabels(t *testing.T) {
	m := dockModel(t, swarmDock(2).addRun("r2", "add tests", 2), 80, 24)
	press(m, "down", "down")
	if m.row(m.dock.sel).kind != rowAgent {
		t.Fatalf("the selection skips the swarm label: %v", m.row(m.dock.sel).kind)
	}
	press(m, "down", "down")
	if r := m.row(m.dock.sel); r.kind != rowAgent || r.run != 1 {
		t.Fatalf("down crosses into the next swarm: %+v", r)
	}
	if !strings.Contains(screen(m), "add tests · running") {
		t.Fatalf("two swarms show their labels:\n%s", screen(m))
	}
}

func TestDockTypingReturnsToPrompt(t *testing.T) {
	m := dockModel(t, commandDock(), 80, 20)
	typeText(m, "hi")
	press(m, "down", "down")
	if !m.dock.focused {
		t.Fatal("down enters the list")
	}
	typeText(m, "!")
	if m.dock.focused || m.editor.Value() != "hi!" {
		t.Fatalf("typing returns to the prompt and types: %q", m.editor.Value())
	}
	press(m, "down", "backspace")
	if m.dock.focused || m.editor.Value() != "hi" {
		t.Fatalf("an editing key returns to the prompt and edits: %q", m.editor.Value())
	}
}

func TestDockHistoryAndQueueStillWork(t *testing.T) {
	m := dockModel(t, swarmDock(3), 80, 24)
	m.history = []string{"older", "newer"}
	m.recall = len(m.history)
	press(m, "up", "up")
	if m.editor.Value() != "older" {
		t.Fatalf("up walks the history: %q", m.editor.Value())
	}
	press(m, "down")
	if m.dock.focused || m.editor.Value() != "newer" {
		t.Fatalf("down walks the history forward first: %q", m.editor.Value())
	}
	press(m, "down")
	if m.dock.focused || m.editor.Value() != "" {
		t.Fatalf("then back to the draft: %q", m.editor.Value())
	}
	press(m, "down")
	if !m.dock.focused {
		t.Fatal("and only then into the list")
	}
	press(m, "esc")

	m.queue.items = []string{"queued"}
	press(m, "up")
	if m.editor.Value() != "queued" || len(m.queue.items) != 0 {
		t.Fatalf("up on an empty prompt still takes back the queued message: %q", m.editor.Value())
	}
}

func TestDockPaletteKeepsDown(t *testing.T) {
	m := dockModel(t, swarmDock(3), 80, 24)
	m.opts.Commands = agentsSet(t, nil)
	typeText(m, "/")
	press(m, "down")
	if m.dock.focused {
		t.Fatal("with the palette open, down moves in the palette")
	}
}

// agentsSet is a command set whose /agents records the agent it opens.
func agentsSet(t *testing.T, got *[]string) *commands.Set {
	t.Helper()
	cat := commands.Catalogue{commands.AgentsName: {Description: "agents", Args: []commands.Arg{{Name: "agent", Kind: commands.ArgText}}}}
	set, err := commands.NewSet(cat, commands.Func{N: commands.AgentsName, F: func(_ context.Context, spec commands.Spec, inv commands.Invocation) commands.Outcome {
		if got != nil {
			*got = append(*got, inv.Arg(spec, "agent"))
		}
		return commands.Open{View: &listView{}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// dockLineWith is the first list line whose text contains s.
func dockLineWith(m *Model, s string) string {
	for _, l := range m.dockLines() {
		if strings.Contains(ansi.Strip(l), s) {
			return l
		}
	}
	return ""
}

func TestDockEnterOpensAgentAndMain(t *testing.T) {
	var got []string
	m := dockModel(t, swarmDock(5), 80, 24)
	m.opts.Commands = agentsSet(t, &got)
	press(m, "down", "down", "down", "enter")
	if len(got) != 1 || got[0] != "r1/s01" || m.panel == nil || m.dock.focused {
		t.Fatalf("enter on an agent opens its focus view: %v", got)
	}
	if m.dock.viewing != "r1/s01" || !strings.Contains(dockLineWith(m, "explore"), m.opts.Kit.Glyphs().Thread.On) {
		t.Fatalf("the viewed agent carries the filled mark: %q", m.dockLines())
	}
	press(m, "esc")
	if m.panel != nil || m.dock.viewing != "" || !strings.Contains(dockLineWith(m, m.opts.Text.DockMain), m.opts.Kit.Glyphs().Thread.Current) {
		t.Fatalf("esc closes the view and main is viewed again: %q", m.dockLines())
	}
	m.scroll(3)
	press(m, "down", "enter")
	if m.panel != nil || m.dock.focused || m.dock.viewing != "" {
		t.Fatal("enter on main shows the conversation")
	}
}

func TestPermissionsKeyOpensPermissions(t *testing.T) {
	var opened bool
	cat := commands.Catalogue{commands.PermissionsName: {Description: "permissions"}}
	set, err := commands.NewSet(cat, commands.Func{N: commands.PermissionsName, F: func(context.Context, commands.Spec, commands.Invocation) commands.Outcome {
		opened = true
		return commands.Open{View: &listView{}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	m := dockModel(t, &fakeDock{}, 80, 20)
	m.opts.Commands = set
	press(m, "shift+tab")
	if !opened || m.panel == nil {
		t.Fatal("the mode line's key opens /permissions")
	}
}

func TestDockKillAsksFirst(t *testing.T) {
	src := commandDock()
	m := dockModel(t, src, 80, 20)
	press(m, "ctrl+k")
	if len(src.killed) != 0 {
		t.Fatal("from the prompt, the kill key does nothing")
	}
	press(m, "down", "down", "ctrl+k")
	if len(src.killed) != 0 || !strings.Contains(screen(m), "again stops #1") {
		t.Fatalf("the first press asks:\n%s", screen(m))
	}
	press(m, "down", "ctrl+k")
	if len(src.killed) != 0 {
		t.Fatal("another key in between cancels")
	}
	press(m, "ctrl+k")
	if len(src.killed) != 1 || src.killed[0] != "2" {
		t.Fatalf("two presses on one command stop it: %v", src.killed)
	}
	press(m, "down", "ctrl+k", "ctrl+k")
	if len(src.killed) != 1 {
		t.Fatal("ended commands are not stopped")
	}
}

func TestDockReadsOnlyVisibleAgents(t *testing.T) {
	src := swarmDock(5000)
	m := dockModel(t, src, 80, 30)
	press(m, "down", "down")
	src.read = 0
	press(m, "down")
	if src.read > m.opts.UI.Dock.MaxRows {
		t.Fatalf("a list of 5000 agents read %d rows for one frame", src.read)
	}
	press(m, "pgdown", "pgdown")
	if m.dock.sel != 2+2*(m.dockRows()-1) {
		t.Fatalf("pgdown pages the selection: %d", m.dock.sel)
	}
	press(m, "end")
	if s := screen(m); !strings.Contains(s, "pkg4999") || strings.Contains(s, "+0 more") {
		t.Fatalf("end reaches the last agent:\n%s", s)
	}
}

func TestDockWatches(t *testing.T) {
	src := commandDock()
	m := testModel(t, fullTurn())
	m.opts.Dock = src
	m.opts.After = func(_ time.Duration, msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
	cmd := m.watchDock()
	if !m.dock.ticking || cmd == nil {
		t.Fatal("running commands tick")
	}
	for i := range src.cmds {
		src.cmds[i].State = domain.ProcessDone
	}
	_, cmd = m.Update(cmd())
	if !m.dock.ticking || cmd == nil {
		t.Fatal("ended commands linger, so the list ticks until its source drops them")
	}
	src.cmds = nil
	m.Update(cmd())
	if m.dock.ticking || !m.dock.waiting {
		t.Fatal("once the list is empty, it waits instead of ticking")
	}
	_, next := m.Update(dockWake{more: false})
	if next != nil || m.dock.waiting {
		t.Fatal("a wait that ends stops the list's watch")
	}
	if s, a, c := m.running(); s != 0 || a != 0 || c != 0 {
		t.Fatal("nothing running")
	}
}
