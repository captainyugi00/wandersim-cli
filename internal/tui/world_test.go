package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/world"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// worldAgents is the crowd of the test worlds.
const worldAgents = 6

// fakeWorlds opens the real world renderer's scene for any run, laid
// out from a demo plan and never fed, so it renders the same every
// time. It counts what it opens and closes.
type fakeWorlds struct {
	tb             testing.TB
	opened, closed []domain.RunID
}

func (f *fakeWorlds) Scene(run domain.RunID) (commands.RunScene, error) {
	cfg := config.Defaults()
	content, err := world.LoadContent(assets.FS())
	if err != nil {
		f.tb.Fatal(err)
	}
	plan := world.NewDemo(content, cfg.World.Demo, worldAgents).Plan()
	f.opened = append(f.opened, run)
	s := world.NewScene(world.SceneOptions{Content: content, Config: cfg.World, FPS: cfg.UI.FPS, Plan: &plan})
	return &countedScene{Scene: s, onClose: func() { f.closed = append(f.closed, run) }}, nil
}

// countedScene reports its close.
type countedScene struct {
	*world.Scene
	onClose func()
	done    bool
}

func (s *countedScene) Close() {
	if !s.done {
		s.done = true
		s.onClose()
	}
	s.Scene.Close()
}

// worldModel is a shell 120 wide and height tall listing src's runs,
// with the world panel over worlds.
func worldModel(t *testing.T, src *fakeDock, worlds *fakeWorlds, height int) *Model {
	t.Helper()
	m := testModel(t, fullTurn())
	m.Update(apiInfo())
	m.opts.Dock, m.opts.World = src, worlds
	m.refreshDock()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: height})
	return m
}

// TestWorldPanelGolden: while a run is active its world shows between
// the transcript and the prompt, ui.world_panel.rows tall, with the
// run's label, status and the key that hides it; a terminal too short
// to keep the transcript's rows hides it.
func TestWorldPanelGolden(t *testing.T) {
	worlds := &fakeWorlds{tb: t}
	m := worldModel(t, oneAgent(), worlds, 40)
	assertFits(t, m, 120, 40)
	s := screen(m)
	if !strings.Contains(s, "api tests") || !strings.Contains(s, "alt+w hides") || len(worlds.opened) != 1 {
		t.Fatalf("the world must show:\n%s", s)
	}
	golden.Assert(t, "world_panel_120x40", s)

	short := worldModel(t, oneAgent(), worlds, 22)
	assertFits(t, short, 120, 22)
	if short.world.scene != nil || strings.Contains(screen(short), "alt+w hides") {
		t.Fatalf("a short terminal hides the world:\n%s", screen(short))
	}
	golden.Assert(t, "world_panel_short", screen(short))
}

// TestWorldPanelToggles: the world key hides the panel and shows it
// again; ui.world_panel.show false starts it hidden.
func TestWorldPanelToggles(t *testing.T) {
	worlds := &fakeWorlds{tb: t}
	m := worldModel(t, oneAgent(), worlds, 40)
	press(m, "alt+w")
	if m.world.scene != nil || len(worlds.closed) != 1 || strings.Contains(screen(m), "alt+w hides") {
		t.Fatalf("the key hides the world:\n%s", screen(m))
	}
	press(m, "alt+w")
	if m.world.scene == nil || len(worlds.opened) != 2 {
		t.Fatal("the key shows it again")
	}

	ui := m.opts.UI
	ui.WorldPanel.Show = false
	hidden := New(Options{Kit: m.opts.Kit, UI: ui, Keys: m.opts.Keys, Text: m.opts.Text, Dock: oneAgent(), World: worlds})
	hidden.refreshDock()
	hidden.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if hidden.world.scene != nil {
		t.Fatal("ui.world_panel.show false starts it hidden")
	}
}

// TestWorldPanelFollowsRuns: with several runs it shows the newest
// active one; selecting another run's agent in the thread list shows
// that run; when the runs end it closes and the ticks stop.
func TestWorldPanelFollowsRuns(t *testing.T) {
	worlds := &fakeWorlds{tb: t}
	src := swarmDock(3).addRun("r2", "add tests", 2)
	m := worldModel(t, src, worlds, 48)
	m.opts.UI.Animations = true
	if m.world.run.ID != "r2" {
		t.Fatalf("showing %q, want the newest run", m.world.run.ID)
	}
	// Down into the list: the main thread, r1's label, then its agents.
	press(m, "down", "down")
	if !m.dock.focused || m.world.run.ID != "r1" {
		t.Fatalf("showing %q, want the selected agent's run", m.world.run.ID)
	}
	press(m, "esc")
	if m.world.run.ID != "r2" {
		t.Fatalf("showing %q after leaving the list", m.world.run.ID)
	}

	m.startTicks()
	m.Update(animTick{gen: m.animGen})
	for i := range src.runs {
		src.runs[i].Status = domain.RunDone
	}
	m.refreshDock()
	m.Update(RefreshMsg{})
	if m.world.scene != nil || len(m.world.lines) != 0 || len(worlds.closed) != len(worlds.opened) {
		t.Fatalf("the world must close when the runs end: opened %v closed %v", worlds.opened, worlds.closed)
	}
	m.Update(animTick{gen: m.animGen})
	if m.ticking {
		t.Fatal("the ticks must stop once no run is active")
	}
}

// TestWorldPanelHidesForViews: an open view takes the room above the
// prompt; the world comes back when it closes.
func TestWorldPanelHidesForViews(t *testing.T) {
	m := worldModel(t, oneAgent(), &fakeWorlds{tb: t}, 40)
	m.Update(AppendMsg{Entry: &UserEntry{Text: "hello"}})
	m.panel = lineView{}
	m.Update(RefreshMsg{})
	if m.world.scene != nil {
		t.Fatal("an open view hides the world")
	}
	m.panel = nil
	m.Update(RefreshMsg{})
	if m.world.scene == nil {
		t.Fatal("the world comes back")
	}
}

// lineView is a one-line view.
type lineView struct{}

func (lineView) Lines(*kit.Kit, int) []string { return []string{"view"} }

func (lineView) Nav(context.Context, commands.Nav) (commands.Outcome, bool) { return nil, false }

func (lineView) Type(string) {}

// BenchmarkWorldPanelFrame is one frame of a shell showing a live run's
// world: the world steps, then the whole screen renders. It must stay
// well inside a frame at ui.fps (docs/performance.md).
func BenchmarkWorldPanelFrame(b *testing.B) {
	worlds := &fakeWorlds{tb: b}
	m := testModel(b, nil)
	m.opts.Dock, m.opts.World = oneAgent(), worlds
	m.refreshDock()
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 48})
	if m.world.scene == nil {
		b.Fatal("no world")
	}
	frame := time.Second / time.Duration(m.opts.UI.FPS)
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		now = now.Add(frame)
		m.tickWorld(now)
		m.layoutWorld()
		_ = m.render()
	}
}
