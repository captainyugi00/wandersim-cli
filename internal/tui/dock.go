package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// DockRun is one swarm run as the dock lists it.
type DockRun struct {
	ID     domain.RunID
	Label  string
	Status domain.RunStatus
	// Agents counts the run's agents; Active, Done, Failed and Stale
	// break them down.
	Agents, Active, Done, Failed, Stale int
	Elapsed                             time.Duration
}

// DockAgent is one agent of an opened run.
type DockAgent struct {
	ID       domain.AgentID
	Status   domain.AgentStatus
	Liveness domain.Liveness
	Layer    domain.LayerID
	Step     domain.StepID
	// Activity is what it does now, on one line.
	Activity string
	Elapsed  time.Duration
}

// DockCommand is one command our agents started.
type DockCommand struct {
	ID      domain.ProcessID
	Agent   domain.AgentID
	Command string
	State   domain.ProcessState
	// Exit is the exit status once it ended; -1 when there is none.
	Exit    int
	Elapsed time.Duration
	// Long and Stale mark one running long, or silent too long.
	Long, Stale bool
	// Tail is its newest output.
	Tail string
}

// DockSource feeds the dock: swarm runs, a window of one run's agents,
// and the commands the agents started, already filtered to what is
// running or ended recently.
type DockSource interface {
	Runs() []DockRun
	// Agents returns at most limit of run's agents from offset on, and
	// how many the run has.
	Agents(run domain.RunID, offset, limit int) ([]DockAgent, int)
	Commands() []DockCommand
	// Wait blocks until something changed (true) or ctx ends (false).
	Wait(ctx context.Context) bool
	// Kill stops a running command the agents started.
	Kill(id domain.ProcessID) error
}

// rowKind is what one dock row shows.
type rowKind uint8

const (
	rowRun rowKind = iota
	rowAgent
	rowCommand
	rowTail
)

// dockRow is one resolved row: its kind, the run or command it belongs
// to, and its index within that run's agents or that command's tail.
type dockRow struct {
	kind  rowKind
	run   int
	cmd   int
	index int
}

// dock is the list of swarms and commands under the status bar.
type dock struct {
	runs []DockRun
	cmds []DockCommand
	// opened runs list their agents; opened commands their output tail.
	opened map[domain.RunID]bool
	tails  map[domain.ProcessID]bool
	// sel is the selected row, top the first row shown.
	sel, top  int
	focused   bool
	collapsed bool
	// confirm is the command a second kill key stops.
	confirm domain.ProcessID
	// note is a one-line result, such as a failed kill.
	note     string
	noteTone kit.Tone
	// lines are rendered in Update, so View only reads them.
	lines []string
	// ticking is set while ticks run; waiting while a Wait is out.
	ticking, waiting bool
	gen              int
}

// dockTick refreshes the dock while something in it runs.
type dockTick struct{ gen int }

// dockWake reports news from the dock's source.
type dockWake struct{ more bool }

// visible reports whether the dock has anything to list.
func (d *dock) visible() bool { return len(d.runs)+len(d.cmds) > 0 }

// busy reports whether anything listed still runs, so elapsed times
// and stale marks move and ticks are worth it.
func (d *dock) busy() bool {
	for _, r := range d.runs {
		if !r.Status.Terminal() {
			return true
		}
	}
	for _, c := range d.cmds {
		if !c.State.Ended() {
			return true
		}
	}
	return false
}

// segment is the rows of one run or command: its own row and, when it
// is opened, its agents or tail lines.
func (m *Model) segments() []int {
	d := &m.dock
	out := make([]int, 0, len(d.runs)+len(d.cmds))
	for _, r := range d.runs {
		n := 1
		if d.opened[r.ID] {
			n += r.Agents
		}
		out = append(out, n)
	}
	for _, c := range d.cmds {
		n := 1
		if d.tails[c.ID] {
			n += len(tailLines(c.Tail, m.opts.UI.Dock.TailRows))
		}
		out = append(out, n)
	}
	return out
}

// rowCount is how many rows the dock lists.
func (m *Model) rowCount() int {
	n := 0
	for _, s := range m.segments() {
		n += s
	}
	return n
}

// row resolves row i.
func (m *Model) row(i int) dockRow {
	segs := m.segments()
	runs := len(m.dock.runs)
	for s, n := range segs {
		if i >= n {
			i -= n
			continue
		}
		switch {
		case s < runs && i == 0:
			return dockRow{kind: rowRun, run: s}
		case s < runs:
			return dockRow{kind: rowAgent, run: s, index: i - 1}
		case i == 0:
			return dockRow{kind: rowCommand, cmd: s - runs}
		default:
			return dockRow{kind: rowTail, cmd: s - runs, index: i - 1}
		}
	}
	return dockRow{kind: rowRun, run: -1}
}

// tailLines are the last n lines of a command's output.
func tailLines(tail string, n int) []string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(tail, "\r\n", "\n"), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines[max(0, len(lines)-n):]
}

// refreshDock rereads the source and keeps the selection in range.
func (m *Model) refreshDock() {
	src := m.opts.Dock
	if src == nil {
		return
	}
	d := &m.dock
	d.runs, d.cmds = src.Runs(), src.Commands()
	if d.opened == nil {
		d.opened, d.tails = map[domain.RunID]bool{}, map[domain.ProcessID]bool{}
	}
	d.sel = min(d.sel, max(0, m.rowCount()-1))
	if !d.visible() {
		d.focused = false
	}
}

// watchDock refreshes the dock, then ticks while something runs and
// waits for news otherwise: an idle dock costs nothing.
func (m *Model) watchDock() tea.Cmd {
	src := m.opts.Dock
	if src == nil {
		return nil
	}
	m.refreshDock()
	d := &m.dock
	if d.busy() {
		if d.ticking {
			return nil
		}
		d.ticking = true
		d.gen++
		return m.opts.after(m.opts.UI.Dock.Refresh.Std(), dockTick{gen: d.gen})
	}
	d.ticking = false
	if d.waiting {
		return nil
	}
	d.waiting = true
	ctx := m.opts.context()
	return func() tea.Msg { return dockWake{more: src.Wait(ctx)} }
}

func (m *Model) onDockTick(msg dockTick) tea.Cmd {
	if msg.gen != m.dock.gen || !m.dock.ticking {
		return nil
	}
	m.dock.ticking = false
	m.refreshInfo()
	return m.watchDock()
}

func (m *Model) onDockWake(msg dockWake) tea.Cmd {
	m.dock.waiting = false
	if !msg.more {
		return nil
	}
	m.refreshInfo()
	return m.watchDock()
}

// dockRows is how many list rows the dock shows: none collapsed, and
// never so many that the transcript loses its last row.
func (m *Model) dockRows() int {
	d := &m.dock
	if !d.visible() || d.collapsed {
		return 0
	}
	room := m.height - chromeRows - len(m.footerLines()) - minTranscriptRows - 1
	return max(0, min(m.rowCount(), m.opts.UI.Dock.MaxRows, room))
}

// dockLines is the rendered dock: its title line, then its rows.
func (m *Model) dockLines() []string {
	if !m.dock.visible() || m.opts.Dock == nil {
		return nil
	}
	return m.dock.lines
}

// layoutDock renders the dock for the current size and selection. It
// runs after every update, reading only the rows it shows.
func (m *Model) layoutDock() {
	d := &m.dock
	if m.opts.Dock == nil || !d.visible() || m.width <= 0 {
		d.lines = nil
		return
	}
	rows := m.dockRows()
	if d.sel < d.top {
		d.top = d.sel
	}
	if rows > 0 && d.sel >= d.top+rows {
		d.top = d.sel - rows + 1
	}
	d.top = max(0, min(d.top, m.rowCount()-rows))
	lines := make([]string, 0, rows+1)
	lines = append(lines, m.dockTitle())
	windows := map[int]agentWindow{}
	for i := d.top; i < d.top+rows; i++ {
		r := m.row(i)
		if r.kind != rowAgent {
			lines = append(lines, m.dockLine(i, m.rowText(r)))
			continue
		}
		w, ok := windows[r.run]
		if !ok {
			// One read per opened run: only the agents this view shows.
			w.base = r.index
			w.agents, _ = m.opts.Dock.Agents(d.runs[r.run].ID, r.index, d.top+rows-i)
			windows[r.run] = w
		}
		text := ""
		if k := r.index - w.base; k < len(w.agents) {
			text = m.agentRow(w.agents[k])
		}
		lines = append(lines, m.dockLine(i, text))
	}
	d.lines = lines
}

// agentWindow is the agents of one run that the dock shows, from base.
type agentWindow struct {
	base   int
	agents []DockAgent
}

// dockLine is a row, on the selection bar when it is selected and the
// dock has focus.
func (m *Model) dockLine(i int, text string) string {
	k := m.opts.Kit
	if m.dock.focused && i == m.dock.sel {
		return k.Row(ansi.Strip(text), true, m.width)
	}
	return k.Truncate("  "+text, m.width)
}

// dockTitle is the dock's first line: what runs, and the keys.
func (m *Model) dockTitle() string {
	k := m.opts.Kit
	t := m.opts.Text
	d := &m.dock
	sw, ag, cm := m.dockCounts()
	counts := []string{counted(t.DockSwarms, sw), counted(t.DockAgents, ag), counted(t.DockCommands, cm)}
	left := k.Paint(kit.TonePrimary, k.Glyphs().Section) + " " + k.Paint(kit.ToneStrong, t.DockTitle) + " " + k.Join(kit.ToneMuted, counts...)
	var hint string
	switch {
	case d.confirm != "":
		hint = k.Paint(kit.ToneDanger, fmt.Sprintf(t.DockConfirm, m.keyName(ActDockKill), d.confirm))
	case d.note != "":
		hint = k.Paint(d.noteTone, d.note)
	case d.focused:
		hint = k.Paint(kit.ToneMuted, fmt.Sprintf(t.DockFocusedHint, m.keyName(ActDockKill)))
	case d.collapsed:
		hint = k.Paint(kit.ToneMuted, fmt.Sprintf(t.DockCollapsedHint, m.keyName(ActDockCollapse)))
	default:
		hint = k.Paint(kit.ToneMuted, fmt.Sprintf(t.DockHint, m.keyName(ActDock)))
	}
	// The hint gives way to the counts, and is cut before it touches them.
	room := m.width - kit.Width(left) - statusGaps
	if room < kit.Width(hint) {
		hint = k.Truncate(hint, max(0, room))
	}
	return k.Spread(k.Truncate(left, m.width), "", hint, m.width)
}

// dockCounts are the running swarms, agents and commands.
func (m *Model) dockCounts() (swarms, agents, cmds int) {
	for _, r := range m.dock.runs {
		if !r.Status.Terminal() {
			swarms++
			agents += r.Active
		}
	}
	for _, c := range m.dock.cmds {
		if !c.State.Ended() {
			cmds++
		}
	}
	return swarms, agents, cmds
}

// rowText renders a run, command or tail row.
func (m *Model) rowText(r dockRow) string {
	switch r.kind {
	case rowRun:
		if r.run < 0 {
			return ""
		}
		return m.runRow(m.dock.runs[r.run])
	case rowCommand:
		return m.commandRow(m.dock.cmds[r.cmd])
	case rowTail:
		k := m.opts.Kit
		c := m.dock.cmds[r.cmd]
		lines := tailLines(c.Tail, m.opts.UI.Dock.TailRows)
		return "    " + k.Paint(kit.ToneDim, k.Glyphs().Box.Vertical+" "+lines[min(r.index, len(lines)-1)])
	case rowAgent:
		return ""
	default:
		return ""
	}
}

// spread puts right at the right end of a dock row.
func (m *Model) spread(left, right string) string {
	return m.opts.Kit.Spread(m.opts.Kit.Truncate(left, max(0, m.width-kit.Width(right)-dockIndent-1)), "", right, m.width-dockIndent)
}

// dockIndent is the space before every row, which the selection bar
// fills.
const dockIndent = 2

func (m *Model) runRow(r DockRun) string {
	k := m.opts.Kit
	t := m.opts.Text
	g := k.Glyphs()
	fold := g.Tree.Closed
	if m.dock.opened[r.ID] {
		fold = g.Tree.Open
	}
	tone := kit.TonePrimary
	switch r.Status {
	case domain.RunFailed, domain.RunCancelled:
		tone = kit.ToneDanger
	case domain.RunDone:
		tone = kit.ToneSuccess
	case domain.RunPlanning, domain.RunRunning, domain.RunVerifying:
	}
	parts := []string{fmt.Sprintf(t.DockRunDone, r.Done, r.Agents)}
	if r.Active > 0 {
		parts = append(parts, fmt.Sprintf(t.DockRunActive, r.Active))
	}
	if r.Failed > 0 {
		parts = append(parts, k.Paint(kit.ToneDanger, fmt.Sprintf(t.DockRunFailed, r.Failed)))
	}
	if r.Stale > 0 {
		parts = append(parts, k.Paint(kit.ToneDanger, fmt.Sprintf(t.DockRunStale, r.Stale)))
	}
	left := k.Paint(kit.ToneMuted, fold) + k.Paint(kit.ToneStrong, r.Label) + "  " + k.Paint(tone, r.Status.String()) + "  " + k.Join(kit.ToneMuted, parts...)
	return m.spread(left, k.Paint(kit.ToneMuted, kit.Ago(r.Elapsed)))
}

func (m *Model) agentRow(a DockAgent) string {
	k := m.opts.Kit
	mark, tone := agentMark(k, a.Status, k.Glyphs().Bullet)
	name := string(a.Step)
	if name == "" {
		name = string(a.ID)
	}
	left := "  " + k.Paint(tone, mark) + " " + k.Paint(kit.ToneText, name)
	if a.Layer != "" {
		left += " " + k.Paint(kit.ToneDim, string(a.Layer))
	}
	left += "  " + k.Paint(kit.ToneMuted, a.Activity)
	right := k.Paint(kit.ToneMuted, kit.Ago(a.Elapsed))
	if a.Liveness != domain.Live {
		right = k.Paint(kit.ToneDanger, a.Liveness.String()) + " " + right
	}
	return m.spread(left, right)
}

func (m *Model) commandRow(c DockCommand) string {
	k := m.opts.Kit
	t := m.opts.Text
	g := k.Glyphs()
	fold := g.Tree.Closed
	if m.dock.tails[c.ID] {
		fold = g.Tree.Open
	}
	state, tone := c.State.String(), kit.TonePrimary
	switch c.State {
	case domain.ProcessDone:
		tone = kit.ToneSuccess
	case domain.ProcessFailed:
		state, tone = fmt.Sprintf(t.DockExit, c.Exit), kit.ToneDanger
	case domain.ProcessKilled:
		tone = kit.ToneDanger
	case domain.ProcessRunning:
	}
	left := k.Paint(kit.ToneMuted, fold) + k.Paint(kit.ToneDim, fmt.Sprintf(t.DockCommandID, c.ID)) + " " +
		k.Paint(kit.ToneStrong, g.Prompt) + " " + k.Paint(kit.ToneText, c.Command) + "  " + k.Paint(kit.ToneMuted, string(c.Agent))
	var flags []string
	if c.Stale {
		flags = append(flags, k.Paint(kit.ToneDanger, t.DockStale))
	}
	if c.Long {
		flags = append(flags, k.Paint(kit.TonePrimary, t.DockLong))
	}
	flags = append(flags, k.Paint(tone, state), k.Paint(kit.ToneMuted, kit.Ago(c.Elapsed)))
	return m.spread(left, strings.Join(flags, " "))
}

// toggleDock gives the dock focus, or hands it back to the prompt.
func (m *Model) toggleDock() {
	d := &m.dock
	if !d.visible() {
		return
	}
	d.focused = !d.focused
	d.collapsed = false
	d.confirm, d.note = "", ""
}

// dockKey handles a key while the dock has focus. It takes every key
// but quitting, so typing never leaks into the prompt or the other way.
func (m *Model) dockKey(act Action, bound bool) (tea.Cmd, bool) {
	d := &m.dock
	if bound && act == ActQuit {
		return nil, false
	}
	confirm := d.confirm
	d.confirm, d.note = "", ""
	if !bound {
		return nil, true
	}
	n := m.rowCount()
	page := max(1, m.dockRows())
	switch act {
	case ActUp:
		d.sel = max(0, d.sel-1)
	case ActDown:
		d.sel = min(max(0, n-1), d.sel+1)
	case ActPageUp:
		d.sel = max(0, d.sel-page)
	case ActPageDown:
		d.sel = min(max(0, n-1), d.sel+page)
	case ActHome, ActTop:
		d.sel = 0
	case ActEnd, ActBottom:
		d.sel = max(0, n-1)
	case ActSubmit:
		return m.dockEnter(), true
	case ActInterrupt, ActDock:
		d.focused = false
	case ActDockCollapse:
		d.collapsed, d.focused = true, false
	case ActDockKill:
		m.dockKill(confirm)
	default:
	}
	return nil, true
}

// dockEnter opens what the selected row names: a run's agents, an
// agent's focus view, or a command's output.
func (m *Model) dockEnter() tea.Cmd {
	d := &m.dock
	r := m.row(d.sel)
	switch r.kind {
	case rowRun:
		if r.run >= 0 {
			id := d.runs[r.run].ID
			d.opened[id] = !d.opened[id]
		}
	case rowAgent:
		got, _ := m.opts.Dock.Agents(d.runs[r.run].ID, r.index, 1)
		if len(got) == 1 {
			d.focused = false
			return m.openCommand(commands.AgentsName, string(got[0].ID))
		}
	case rowCommand, rowTail:
		id := d.cmds[r.cmd].ID
		d.tails[id] = !d.tails[id]
		if r.kind == rowTail {
			d.sel -= r.index + 1
		}
	}
	return nil
}

// dockKill asks before it stops the selected command: the first key
// names it, the second stops it.
func (m *Model) dockKill(confirm domain.ProcessID) {
	d := &m.dock
	r := m.row(d.sel)
	if r.kind != rowCommand && r.kind != rowTail {
		return
	}
	c := d.cmds[r.cmd]
	if c.State.Ended() {
		return
	}
	if confirm != c.ID {
		d.confirm = c.ID
		return
	}
	if err := m.opts.Dock.Kill(c.ID); err != nil {
		d.note, d.noteTone = err.Error(), kit.ToneDanger
		return
	}
	d.note, d.noteTone = fmt.Sprintf(m.opts.Text.DockKilled, c.ID), kit.ToneMuted
	m.refreshDock()
}
