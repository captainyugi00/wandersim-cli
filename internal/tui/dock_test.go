package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// fakeDock is a DockSource over fixed data. It counts agent reads, to
// show the dock reads only the rows it shows.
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

func swarmDock(agents int) *fakeDock {
	f := &fakeDock{agents: map[domain.RunID][]DockAgent{}}
	f.runs = []DockRun{{
		ID: "r1", Label: "rename close", Status: domain.RunRunning,
		Agents: agents, Active: agents - 2, Done: 1, Failed: 1, Stale: 1, Elapsed: 95 * time.Second,
	}}
	for i := range agents {
		a := DockAgent{
			ID: domain.AgentID(fmt.Sprintf("r1/s%02d", i)), Step: domain.StepID(fmt.Sprintf("s%02d", i)),
			Layer: "L1", Status: domain.AgentWorking, Liveness: domain.Live, Activity: fmt.Sprintf("edit_file pkg%02d/a.go", i),
			Elapsed: time.Duration(i) * time.Second,
		}
		switch i {
		case 0:
			a.Status = domain.AgentDone
		case 1:
			a.Status, a.Activity = domain.AgentFailed, "tests failed"
		case 2:
			a.Liveness = domain.Stale
		}
		f.agents["r1"] = append(f.agents["r1"], a)
	}
	return f
}

func commandDock() *fakeDock {
	return &fakeDock{cmds: []DockCommand{
		{ID: "1", Agent: "r1/s03", Command: "go test ./...", State: domain.ProcessRunning, Exit: -1, Elapsed: 45 * time.Second, Long: true, Tail: "ok pkg/a\nok pkg/b\n"},
		{ID: "2", Agent: "r1/s04", Command: "npm run dev", State: domain.ProcessRunning, Exit: -1, Elapsed: 3 * time.Minute, Long: true, Stale: true},
		{ID: "3", Agent: "main", Command: "go vet ./...", State: domain.ProcessDone, Exit: 0, Elapsed: 2 * time.Second},
		{ID: "4", Agent: "r1/s05", Command: "make lint", State: domain.ProcessFailed, Exit: 2, Elapsed: 8 * time.Second},
	}}
}

func dockModel(t *testing.T, src DockSource, width, height int) *Model {
	t.Helper()
	m := testModel(t, fullTurn())
	m.opts.Dock = src
	m.refreshDock()
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func TestDockGolden(t *testing.T) {
	cases := []struct {
		name  string
		src   *fakeDock
		w, h  int
		setup func(m *Model)
	}{
		{name: "dock_swarm_collapsed", src: swarmDock(5), w: 80, h: 20},
		{name: "dock_swarm_expanded", src: swarmDock(5), w: 80, h: 20, setup: func(m *Model) {
			press(m, "ctrl+l", "enter")
		}},
		{name: "dock_many_agents_scrolled", src: swarmDock(3000), w: 80, h: 22, setup: func(m *Model) {
			press(m, "ctrl+l", "enter")
			for range 40 {
				press(m, "down")
			}
		}},
		{name: "dock_commands", src: commandDock(), w: 80, h: 20},
		{name: "dock_focused", src: commandDock(), w: 80, h: 20, setup: func(m *Model) {
			press(m, "ctrl+l", "enter")
		}},
		{name: "dock_narrow", src: commandDock(), w: 40, h: 16, setup: func(m *Model) {
			m.dock.runs = swarmDock(4).runs
		}},
		{name: "dock_folded", src: commandDock(), w: 80, h: 20, setup: func(m *Model) {
			press(m, "alt+l")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := dockModel(t, tc.src, tc.w, tc.h)
			if tc.setup != nil {
				tc.setup(m)
				m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			}
			assertFits(t, m, tc.w, tc.h)
			golden.Assert(t, tc.name, screen(m))
		})
	}
}

func TestDockHiddenWhenEmpty(t *testing.T) {
	m := dockModel(t, &fakeDock{}, testWidth, testHeight)
	if m.dockLines() != nil {
		t.Fatal("an empty dock takes no rows")
	}
	golden.Assert(t, "layout_empty", screen(m))
	press(m, "ctrl+l")
	if m.dock.focused {
		t.Fatal("an empty dock cannot take focus")
	}
}

func TestDockReadsOnlyVisibleAgents(t *testing.T) {
	src := swarmDock(5000)
	m := dockModel(t, src, 80, 24)
	press(m, "ctrl+l", "enter")
	src.read = 0
	press(m, "down")
	if src.read > m.opts.UI.Dock.MaxRows {
		t.Fatalf("a dock of 5000 agents read %d rows for one frame", src.read)
	}
	press(m, "pgdown", "pgdown")
	if m.dock.sel != 1+2*m.dockRows() || !strings.Contains(screen(m), "s0") {
		t.Fatalf("pgdown pages the selection: %d", m.dock.sel)
	}
	press(m, "end")
	if !strings.Contains(screen(m), "s4999") {
		t.Fatalf("end reaches the last agent:\n%s", screen(m))
	}
}

func TestDockFocusDoesNotHijackTyping(t *testing.T) {
	m := dockModel(t, commandDock(), 80, 20)
	typeText(m, "hi")
	press(m, "down")
	if m.editor.Value() != "hi" || m.dock.focused || m.dock.sel != 0 {
		t.Fatal("unfocused, keys go to the prompt")
	}
	press(m, "ctrl+l")
	typeText(m, "xyz")
	press(m, "down", "down")
	if m.editor.Value() != "hi" || m.dock.sel != 2 {
		t.Fatalf("focused, the dock takes keys: %q sel %d", m.editor.Value(), m.dock.sel)
	}
	press(m, "esc")
	if m.dock.focused {
		t.Fatal("esc hands focus back")
	}
	typeText(m, "!")
	if m.editor.Value() != "hi!" {
		t.Fatal("typing reaches the prompt again")
	}
}

func TestDockKillAsksFirst(t *testing.T) {
	src := commandDock()
	m := dockModel(t, src, 80, 20)
	press(m, "ctrl+k")
	if len(src.killed) != 0 {
		t.Fatal("unfocused, the kill key does nothing")
	}
	press(m, "ctrl+l", "ctrl+k")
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

func TestDockEnterOpensAgent(t *testing.T) {
	var got []string
	cat := commands.Catalogue{commands.AgentsName: {Description: "agents", Args: []commands.Arg{{Name: "agent", Kind: commands.ArgText}}}}
	set, err := commands.NewSet(cat, commands.Func{N: commands.AgentsName, F: func(_ context.Context, spec commands.Spec, inv commands.Invocation) commands.Outcome {
		got = append(got, inv.Arg(spec, "agent"))
		return commands.Open{View: &listView{}}
	}})
	if err != nil {
		t.Fatal(err)
	}
	m := dockModel(t, swarmDock(5), 80, 20)
	m.opts.Commands = set
	press(m, "ctrl+l", "enter", "down", "down", "enter")
	if len(got) != 1 || got[0] != "r1/s01" || m.panel == nil || m.dock.focused {
		t.Fatalf("enter on an agent opens its focus view: %v", got)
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
	m.Update(cmd())
	if m.dock.ticking || !m.dock.waiting {
		t.Fatal("once nothing runs, the dock waits instead of ticking")
	}
	_, next := m.Update(dockWake{more: false})
	if next != nil || m.dock.waiting {
		t.Fatal("a wait that ends stops the dock's watch")
	}
	if s, a, c := m.running(); s != 0 || a != 0 || c != 0 {
		t.Fatal("nothing running")
	}
}
