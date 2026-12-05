package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// WorldSource opens a swarm run's world: the scene /workflows shows,
// following the run's events.
type WorldSource interface {
	Scene(run domain.RunID) (commands.RunScene, error)
}

// worldPanel is the running swarm's world, shown between the transcript
// and the prompt while a run is active (ui.world_panel). It follows the
// newest active run, or the run of the agent selected in the thread
// list, and closes when no run is active: the run's report stays in the
// transcript. It ticks only while it shows and moves.
type worldPanel struct {
	// hidden is the user's choice (the world key); ui.world_panel.show
	// is the default.
	hidden bool
	run    DockRun
	scene  commands.RunScene
	// failed is a run whose world would not open, so it is not retried
	// on every update.
	failed domain.RunID
	// waking is set while a still scene's Wait runs.
	waking bool
	// lines are rendered in Update, so View only reads them.
	lines []string
}

// worldWake reports news from a still world.
type worldWake struct {
	scene commands.RunScene
	more  bool
}

// worldHeadRows is the title line above the scene.
const worldHeadRows = 1

// toggleWorld shows or hides the world panel.
func (m *Model) toggleWorld() tea.Cmd {
	m.world.hidden = !m.world.hidden
	return m.syncWorld()
}

// worldTarget is the run the panel shows: the run of the thread
// selected in the list, while it is active, else the newest active run.
func (m *Model) worldTarget() (DockRun, bool) {
	d := &m.dock
	if d.focused {
		if r := m.row(d.sel); (r.kind == rowAgent || r.kind == rowRun) && !d.runs[r.run].Status.Terminal() {
			return d.runs[r.run], true
		}
	}
	for i := len(d.runs) - 1; i >= 0; i-- {
		if !d.runs[i].Status.Terminal() {
			return d.runs[i], true
		}
	}
	return DockRun{}, false
}

// worldFits reports whether the panel fits: the screen keeps
// ui.layout.min_transcript_rows of transcript with it, the gaps
// collapsed, the thread list whole and the prompt, so a short terminal
// hides the world before it cuts the transcript.
func (m *Model) worldFits() bool {
	need := chromeRows + len(m.footerLines()) + 1 + m.opts.UI.Layout.MinTranscriptRows + m.opts.UI.WorldPanel.Rows
	if m.modeLine() != "" {
		need++
	}
	if m.opts.Dock != nil {
		need += min(m.rowCount(), m.opts.UI.Dock.MaxRows)
	}
	return m.height >= need
}

// worldRows is how many rows the panel takes: none while it is closed.
func (m *Model) worldRows() int {
	if m.world.scene == nil {
		return 0
	}
	return m.opts.UI.WorldPanel.Rows
}

// syncWorld opens, switches or closes the scene for what the panel
// should show now. It runs after every update; opening a scene starts
// the ticks.
func (m *Model) syncWorld() tea.Cmd {
	w := &m.world
	run, ok := m.worldTarget()
	show := ok && m.opts.World != nil && !w.hidden && m.panel == nil && m.width > 0 && m.worldFits()
	if !show {
		m.closeWorld()
		return nil
	}
	if w.scene != nil && w.run.ID == run.ID {
		w.run = run
		return nil
	}
	m.closeWorld()
	if run.ID == w.failed {
		return nil
	}
	scene, err := m.opts.World.Scene(run.ID)
	if err != nil {
		w.failed = run.ID
		return nil
	}
	w.run, w.scene = run, scene
	scene.Resize(m.width, m.opts.UI.WorldPanel.Rows-worldHeadRows)
	return m.startTicks()
}

// closeWorld closes the scene, if one is open.
func (m *Model) closeWorld() {
	w := &m.world
	if w.scene != nil {
		w.scene.Close()
	}
	w.scene, w.run, w.waking, w.lines = nil, DockRun{}, false, nil
}

// tickWorld advances the world and reports whether it still moves.
func (m *Model) tickWorld(now time.Time) bool {
	if m.world.scene == nil {
		return false
	}
	m.world.scene.Tick(now)
	return m.world.scene.Animating()
}

// waitWorld waits, off the update loop, for news from a still world,
// so the ticks can stop without missing what comes next.
func (m *Model) waitWorld() tea.Cmd {
	w := &m.world
	if w.scene == nil || w.waking {
		return nil
	}
	w.waking = true
	scene, ctx := w.scene, m.opts.context()
	return func() tea.Msg { return worldWake{scene: scene, more: scene.Wait(ctx)} }
}

// onWorldWake restarts the ticks when the world has news.
func (m *Model) onWorldWake(msg worldWake) tea.Cmd {
	if msg.scene != m.world.scene {
		return nil
	}
	m.world.waking = false
	if msg.more {
		return m.startTicks()
	}
	return nil
}

// layoutWorld renders the panel for the current size: the title line,
// then the scene, exactly ui.world_panel.rows lines.
func (m *Model) layoutWorld() {
	w := &m.world
	rows := m.worldRows()
	if rows == 0 {
		w.lines = nil
		return
	}
	k := m.opts.Kit
	r := w.run
	head := k.Paint(kit.TonePrimary, k.Glyphs().Section) + " " + k.Paint(kit.ToneStrong, r.Label) + " " +
		k.Chip(r.Status.String(), kit.Filled) + " " + k.Paint(kit.ToneMuted, fmt.Sprintf(m.opts.Text.DockRunDone, r.Done, r.Agents)) +
		"  " + k.Paint(kit.ToneDim, fmt.Sprintf(m.opts.Text.WorldHint, m.keyName(ActWorld)))
	lines := make([]string, 0, rows)
	lines = append(lines, k.Truncate(head, m.width))
	scene := w.scene.Lines(k, m.width, rows-worldHeadRows)
	lines = append(lines, scene[:min(len(scene), rows-worldHeadRows)]...)
	for len(lines) < rows {
		lines = append(lines, "")
	}
	w.lines = lines
}
