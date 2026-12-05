package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/output"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// DockRun is one swarm run as the thread list groups its agents.
type DockRun struct {
	ID     domain.RunID
	Label  string
	Status domain.RunStatus
	// Agents counts the run's agents; Active, Done, Failed and Stale
	// break them down.
	Agents, Active, Done, Failed, Stale int
	Elapsed                             time.Duration
}

// DockAgent is one agent of a listed run.
type DockAgent struct {
	ID       domain.AgentID
	Status   domain.AgentStatus
	Liveness domain.Liveness
	Layer    domain.LayerID
	Step     domain.StepID
	// Role is the step's kind of work; the list names the agent by it.
	Role string
	// Activity is what it does now, on one line.
	Activity string
	Elapsed  time.Duration
	// Tokens adds up its model calls.
	Tokens int64
}

// DockCommand is one command our agents started.
type DockCommand struct {
	ID    domain.ProcessID
	Agent domain.AgentID
	// Call is the tool call that ran it; the output key opens that
	// call's output when the transcript shows it.
	Call    domain.ToolCallID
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

// DockSource feeds the thread list: swarm runs, a window of one run's
// agents, and the commands the agents started, already filtered to
// what is running or ended recently.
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

// rowKind is what one line of the thread list shows.
type rowKind uint8

const (
	// rowNone is past the end of the list.
	rowNone rowKind = iota
	// rowMain is the main conversation.
	rowMain
	// rowRun is a swarm's label, shown when several swarms are listed.
	rowRun
	rowAgent
	rowCommand
	// rowTail is a line of an opened command's output.
	rowTail
)

// selectable reports whether the selection can rest on the line.
func (k rowKind) selectable() bool {
	switch k {
	case rowMain, rowAgent, rowCommand:
		return true
	case rowNone, rowRun, rowTail:
		return false
	}
	return false
}

// dockRow is one resolved line: its kind, the run or command it
// belongs to, and its index within that run's agents or that command's
// tail.
type dockRow struct {
	kind  rowKind
	run   int
	cmd   int
	index int
}

// dock is the thread list under the mode line: the main thread, the
// agents of every listed swarm, and the commands they started.
type dock struct {
	runs []DockRun
	cmds []DockCommand
	// tails are the commands whose output is opened; shown keeps their
	// rendered output rows.
	tails map[domain.ProcessID]bool
	shown map[domain.ProcessID]tailRows
	// sel is the selected line, top the first line shown.
	sel, top int
	focused  bool
	// viewing is the agent whose focus view the list opened; empty
	// while the conversation shows.
	viewing domain.AgentID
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

// dockTick refreshes the list while something in it runs.
type dockTick struct{ gen int }

// dockWake reports news from the list's source.
type dockWake struct{ more bool }

// visible reports whether anything beside the main thread is listed.
func (d *dock) visible() bool { return len(d.runs)+len(d.cmds) > 0 }

// busy reports whether anything is listed: running work moves its
// elapsed times and stale marks, and ended work lingers only until a
// refresh drops it, so ticks are worth it until the list is empty.
func (d *dock) busy() bool { return d.visible() }

// grouped reports whether the agents show under their swarm's label:
// only when more than one swarm is listed.
func (d *dock) grouped() bool { return len(d.runs) > 1 }

// labelRows is the label line each run takes.
func (d *dock) labelRows() int {
	if d.grouped() {
		return 1
	}
	return 0
}

// tailRows is how many output lines command c shows.
func (m *Model) tailRows(c DockCommand) int {
	if !m.dock.tails[c.ID] {
		return 0
	}
	return min(output.Count(c.Tail), m.opts.UI.Dock.TailRows)
}

// tailRows are an opened command's output rows as rendered for a kit,
// a width and the output so far.
type tailRows struct {
	kit   *kit.Kit
	width int
	tail  string
	rows  []string
}

// tailView renders command c's output tail through the shared output
// component, once per change of its output, the kit or the width.
func (m *Model) tailView(c DockCommand) []string {
	k := m.opts.Kit
	t := m.dock.shown[c.ID]
	if t.rows != nil && t.kit == k && t.width == m.width && t.tail == c.Tail {
		return t.rows
	}
	lead, indent := output.Gutter(k)
	pad := spaces(dockIndent)
	lines := output.Tail(c.Tail, nil, m.opts.UI.Dock.TailRows, outputOptions(k, m.opts.UI))
	rows := output.Render(k, lines, m.width-dockIndent, output.Shape{Lead: pad + lead, Indent: pad + indent})
	if m.dock.shown == nil {
		m.dock.shown = map[domain.ProcessID]tailRows{}
	}
	m.dock.shown[c.ID] = tailRows{kit: k, width: m.width, tail: c.Tail, rows: rows}
	return rows
}

// rowCount is how many lines the list has, the main thread's included.
func (m *Model) rowCount() int {
	d := &m.dock
	n := 1
	for _, r := range d.runs {
		n += d.labelRows() + r.Agents
	}
	for _, c := range d.cmds {
		n += 1 + m.tailRows(c)
	}
	return n
}

// threadCount is how many lines the selection can rest on.
func (m *Model) threadCount() int {
	n := 1 + len(m.dock.cmds)
	for _, r := range m.dock.runs {
		n += r.Agents
	}
	return n
}

// row resolves line i.
func (m *Model) row(i int) dockRow {
	d := &m.dock
	if i == 0 {
		return dockRow{kind: rowMain}
	}
	i--
	label := d.labelRows()
	for s, r := range d.runs {
		if n := label + r.Agents; i >= n {
			i -= n
			continue
		}
		if i < label {
			return dockRow{kind: rowRun, run: s}
		}
		return dockRow{kind: rowAgent, run: s, index: i - label}
	}
	for c, cmd := range d.cmds {
		if n := 1 + m.tailRows(cmd); i >= n {
			i -= n
			continue
		}
		if i == 0 {
			return dockRow{kind: rowCommand, cmd: c}
		}
		return dockRow{kind: rowTail, cmd: c, index: i - 1}
	}
	return dockRow{kind: rowNone}
}

// refreshDock rereads the source and keeps the selection in range.
func (m *Model) refreshDock() {
	src := m.opts.Dock
	if src == nil {
		return
	}
	d := &m.dock
	d.runs, d.cmds = src.Runs(), src.Commands()
	if d.tails == nil {
		d.tails = map[domain.ProcessID]bool{}
	}
	// Rendered tails go with their commands.
	shown := make(map[domain.ProcessID]tailRows, len(d.shown))
	for _, c := range d.cmds {
		if t, ok := d.shown[c.ID]; ok && d.tails[c.ID] {
			shown[c.ID] = t
		}
	}
	d.shown = shown
	d.sel = m.settle(min(d.sel, m.rowCount()-1), -1)
}

// settle moves line i to the nearest line the selection can rest on,
// looking in direction dir first; the main thread always can.
func (m *Model) settle(i, dir int) int {
	n := m.rowCount()
	i = max(0, min(i, n-1))
	for _, step := range []int{dir, -dir} {
		for j := i; j >= 0 && j < n; j += step {
			if m.row(j).kind.selectable() {
				return j
			}
		}
	}
	return 0
}

// watchDock refreshes the list, then ticks while something runs and
// waits for news otherwise: an idle list costs nothing.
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

// modeRows are the lines from the prompt's bottom rule to the mode
// line: the rule, then a blank line and the mode line when it has
// something to say.
func (m *Model) modeLines() []string {
	lines := []string{m.opts.Kit.Rule(m.width)}
	if mode := m.modeLine(); mode != "" {
		lines = append(append(lines, blanks(m.gap())...), mode)
	}
	return lines
}

// dockGaps are the section gaps besides the mode line's that a shown
// list brings along: above the prompt, above the list and above the
// status bar.
const dockGaps = 3

// dockRows is how many list lines show: at most ui.dock.max_rows, and
// never so many that the prompt or the transcript's last row is pushed
// off screen. The gap above the list is not counted.
func (m *Model) dockRows() int {
	if m.opts.Dock == nil {
		return 0
	}
	room := m.height - chromeRows - len(m.footerLines()) - len(m.modeLines()) - minTranscriptRows - dockGaps*m.gap() - m.worldRows()
	return max(0, min(m.rowCount(), m.opts.UI.Dock.MaxRows, room))
}

// dockLines is the rendered list, after the section gap.
func (m *Model) dockLines() []string {
	if m.opts.Dock == nil {
		return nil
	}
	return m.dock.lines
}

// layoutDock renders the list for the current size and selection. It
// runs after every update, reading only the agents it shows.
func (m *Model) layoutDock() {
	d := &m.dock
	d.lines = nil
	if m.panel == nil {
		d.viewing = ""
	}
	rows := m.dockRows()
	if rows <= 0 || m.width <= 0 {
		return
	}
	total := m.rowCount()
	shown := rows
	if total > rows {
		// The last row says how many more there are.
		shown = rows - 1
	}
	if !d.focused {
		d.top = 0
	}
	if d.sel < d.top {
		d.top = d.sel
	}
	if shown > 0 && d.sel >= d.top+shown {
		d.top = d.sel - shown + 1
	}
	d.top = max(0, min(d.top, total-shown))
	lines := make([]string, 0, rows+m.gap())
	lines = append(lines, blanks(m.gap())...)
	windows := map[int]agentWindow{}
	threads := 0
	for i := d.top; i < d.top+shown; i++ {
		r := m.row(i)
		if r.kind.selectable() {
			threads++
		}
		if r.kind != rowAgent {
			lines = append(lines, m.dockLine(m.rowText(i, r)))
			continue
		}
		w, ok := windows[r.run]
		if !ok {
			// One read per listed run: only the agents this view shows.
			w.base = r.index
			w.agents, _ = m.opts.Dock.Agents(d.runs[r.run].ID, r.index, d.top+shown-i)
			windows[r.run] = w
		}
		text := ""
		if k := r.index - w.base; k < len(w.agents) {
			text = m.agentRow(i, w.agents[k])
		}
		lines = append(lines, m.dockLine(text))
	}
	if more := m.threadCount() - threads; total > shown && more > 0 {
		k := m.opts.Kit
		lines = append(lines, m.dockLine(k.Paint(kit.ToneDim, fmt.Sprintf(m.opts.Text.DockMore, more))))
	}
	d.lines = lines
}

// agentWindow is the agents of one run that the list shows, from base.
type agentWindow struct {
	base   int
	agents []DockAgent
}

// dockIndent is the space before every line.
const dockIndent = 2

// dockLine indents a line and cuts it to the width.
func (m *Model) dockLine(text string) string {
	return m.opts.Kit.Truncate(spaces(dockIndent)+text, m.width)
}

// dockHint is the right end of the mode line: how to reach the list,
// how to use it, or what a kill asks or did. It is urgent while the
// list has focus or a kill speaks: the mode line's items then give way
// to it.
func (m *Model) dockHint() (hint string, urgent bool) {
	k := m.opts.Kit
	t := m.opts.Text
	d := &m.dock
	switch {
	case m.opts.Dock == nil:
		return "", false
	case d.confirm != "":
		return k.Paint(kit.ToneDanger, fmt.Sprintf(t.DockConfirm, m.keyName(ActDockKill), d.confirm)), true
	case d.note != "":
		return k.Paint(d.noteTone, d.note), true
	case d.focused:
		return k.Paint(kit.ToneDim, fmt.Sprintf(t.DockFocusedHint, m.keyName(ActDockKill))), true
	case d.visible():
		return k.Paint(kit.ToneDim, fmt.Sprintf(t.DockHint, m.keyName(ActDown))), false
	}
	return "", false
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

// current reports whether line i carries the filled mark: the
// selection while the list has focus, the thread on screen otherwise.
func (m *Model) current(i int, agent domain.AgentID) bool {
	d := &m.dock
	if d.focused {
		return i == d.sel
	}
	if agent == "" {
		return i == 0 && d.viewing == ""
	}
	return agent == d.viewing
}

// mark is a thread's marker, toned: the selection's or the viewed
// thread's in the primary tone, a stale or failed one's in danger.
func (m *Model) mark(current, warn bool) string {
	k := m.opts.Kit
	g := k.Glyphs().Thread
	glyph, tone := g.Off, kit.ToneDim
	if current {
		glyph, tone = g.On, kit.TonePrimary
	}
	if warn {
		tone = kit.ToneDanger
	}
	return k.Paint(tone, glyph)
}

// nameTone is a thread's name tone: strong when it is current.
func nameTone(current bool) kit.Tone {
	if current {
		return kit.ToneStrong
	}
	return kit.ToneText
}

// rowText renders every line but an agent's.
func (m *Model) rowText(i int, r dockRow) string {
	k := m.opts.Kit
	switch r.kind {
	case rowMain:
		g := k.Glyphs().Thread
		cur := m.current(i, "")
		glyph, tone := g.Other, kit.ToneDim
		if cur {
			glyph, tone = g.Current, kit.TonePrimary
		}
		return k.Paint(tone, glyph) + " " + k.Paint(nameTone(cur), m.opts.Text.DockMain)
	case rowRun:
		return m.runLabel(m.dock.runs[r.run])
	case rowCommand:
		return m.commandRow(i, m.dock.cmds[r.cmd])
	case rowTail:
		rows := m.tailView(m.dock.cmds[r.cmd])
		return rows[min(r.index, len(rows)-1)]
	case rowNone, rowAgent:
	}
	return ""
}

// spread puts the right parts at the right end of a list line. On a
// narrow terminal they go, last first, before the left loses any of
// its first keep cells: a thread's mark and name.
func (m *Model) spread(left string, keep int, right ...string) string {
	k := m.opts.Kit
	width := m.width - dockIndent
	joined := m.joinParts(right...)
	if kit.Width(left) > keep {
		// A cut left ends in an ellipsis, after the cells it keeps.
		keep += kit.Width(k.Glyphs().Ellipsis)
	}
	for len(right) > 0 && width-kit.Width(joined)-1 < keep {
		right = right[:len(right)-1]
		joined = m.joinParts(right...)
	}
	return k.Spread(k.Truncate(left, max(0, width-kit.Width(joined)-1)), "", joined, width)
}

// runLabel is a swarm's dim label line above its agents.
func (m *Model) runLabel(r DockRun) string {
	t := m.opts.Text
	parts := []string{r.Label, r.Status.String(), fmt.Sprintf(t.DockRunDone, r.Done, r.Agents)}
	if r.Failed > 0 {
		parts = append(parts, fmt.Sprintf(t.DockRunFailed, r.Failed))
	}
	if r.Stale > 0 {
		parts = append(parts, fmt.Sprintf(t.DockRunStale, r.Stale))
	}
	return m.opts.Kit.Join(kit.ToneDim, parts...)
}

func (m *Model) agentRow(i int, a DockAgent) string {
	k := m.opts.Kit
	t := m.opts.Text
	cur := m.current(i, a.ID)
	stale := a.Liveness != domain.Live
	name := a.Role
	if name == "" {
		name = string(a.Step)
	}
	if name == "" {
		name = string(a.ID)
	}
	head := m.mark(cur, stale || a.Status == domain.AgentFailed) + " " + k.Paint(nameTone(cur), name)
	if m.dock.grouped() {
		head = spaces(dockIndent) + head
	}
	var right []string
	if stale {
		right = append(right, k.Paint(kit.ToneDanger, t.DockStale))
	}
	if a.Status.Terminal() {
		_, tone := agentMark(k, a.Status, "")
		right = append(right, k.Paint(tone, a.Status.String()))
	}
	right = append(right, k.Paint(kit.ToneMuted, kit.Span(a.Elapsed)))
	if a.Tokens > 0 {
		right = append(right, k.Paint(kit.ToneMuted, k.Glyphs().Thread.Tokens+" "+kit.Count(a.Tokens)))
	}
	return m.spread(head+"  "+k.Paint(kit.ToneMuted, a.Activity), kit.Width(head), right...)
}

func (m *Model) commandRow(i int, c DockCommand) string {
	k := m.opts.Kit
	t := m.opts.Text
	g := k.Glyphs()
	// Running work reads in full; ended work lingers dim, failed work
	// in the error style, until the source drops it.
	state, tone, name := c.State.String(), kit.TonePrimary, nameTone(false)
	switch c.State {
	case domain.ProcessDone:
		tone, name = kit.ToneDim, kit.ToneDim
	case domain.ProcessFailed:
		state, tone, name = fmt.Sprintf(t.DockExit, c.Exit), kit.ToneDanger, kit.ToneMuted
	case domain.ProcessKilled:
		tone, name = kit.ToneDanger, kit.ToneMuted
	case domain.ProcessRunning:
	}
	cur := m.dock.focused && i == m.dock.sel
	if cur {
		name = nameTone(cur)
	}
	// A command is one line, however it was written.
	command := strings.Join(strings.Fields(c.Command), " ")
	prefix := m.mark(cur, c.Stale) + " " + k.Paint(kit.ToneStrong, g.Prompt) + " "
	left := prefix + k.Paint(name, command) + "  " + k.Paint(kit.ToneDim, fmt.Sprintf(t.DockCommandID, c.ID)+" "+string(c.Agent))
	// A long command is cut to its first cells, so the state and the
	// elapsed time stay on the line.
	keep := kit.Width(prefix) + min(kit.Width(command), m.opts.UI.Dock.CommandKeep)
	var right []string
	if c.Stale {
		right = append(right, k.Paint(kit.ToneDanger, t.DockStale))
	}
	if c.Long {
		right = append(right, k.Paint(kit.TonePrimary, t.DockLong))
	}
	right = append(right, k.Paint(tone, state), k.Paint(kit.ToneMuted, kit.Span(c.Elapsed)))
	return m.spread(left, keep, right...)
}

// focusDock moves the selection from the prompt to the main thread.
func (m *Model) focusDock() bool {
	if m.opts.Dock == nil || m.dockRows() == 0 {
		return false
	}
	d := &m.dock
	d.focused, d.sel, d.top = true, 0, 0
	d.confirm, d.note = "", ""
	return true
}

// blurDock hands the keys back to the prompt.
func (m *Model) blurDock() {
	d := &m.dock
	d.focused, d.sel, d.top = false, 0, 0
	d.confirm, d.note = "", ""
}

// dockKey handles a key while the list has focus. It moves the
// selection, opens, kills and leaves; any other key goes back to the
// prompt and does there what it does, so typing never gets lost.
func (m *Model) dockKey(act Action, bound bool) (tea.Cmd, bool) {
	d := &m.dock
	confirm := d.confirm
	d.confirm, d.note = "", ""
	n := m.rowCount()
	page := max(1, m.dockRows()-1)
	switch {
	case !bound:
	case act == ActUp && m.settle(d.sel-1, -1) >= d.sel:
		// Up from the first line returns to the prompt.
		m.blurDock()
		return nil, true
	case act == ActUp:
		d.sel = m.settle(d.sel-1, -1)
		return nil, true
	case act == ActDown:
		d.sel = m.settle(min(n-1, d.sel+1), 1)
		return nil, true
	case act == ActPageUp:
		d.sel = m.settle(d.sel-page, -1)
		return nil, true
	case act == ActPageDown:
		d.sel = m.settle(d.sel+page, 1)
		return nil, true
	case act == ActHome || act == ActTop:
		d.sel = 0
		return nil, true
	case act == ActEnd || act == ActBottom:
		d.sel = m.settle(n-1, -1)
		return nil, true
	case act == ActSubmit:
		return m.dockEnter(), true
	case act == ActInterrupt:
		m.blurDock()
		return nil, true
	case act == ActDockKill:
		m.dockKill(confirm)
		return nil, true
	case act == ActToggleOutput:
		return m.dockOutput(), true
	}
	m.blurDock()
	return nil, false
}

// dockEnter opens the selected thread: the conversation, an agent's
// focus view, or a command's output.
func (m *Model) dockEnter() tea.Cmd {
	d := &m.dock
	r := m.row(d.sel)
	switch r.kind {
	case rowMain:
		m.blurDock()
		var cmd tea.Cmd
		if m.panel != nil {
			cmd = m.closeView(nil, true)
		}
		m.transcript.Bottom()
		return cmd
	case rowAgent:
		got, _ := m.opts.Dock.Agents(d.runs[r.run].ID, r.index, 1)
		if len(got) == 1 {
			m.blurDock()
			cmd := m.openCommand(commands.AgentsName, string(got[0].ID))
			if m.panel != nil {
				d.viewing = got[0].ID
			}
			return cmd
		}
	case rowCommand:
		id := d.cmds[r.cmd].ID
		d.tails[id] = !d.tails[id]
	case rowNone, rowRun, rowTail:
	}
	return nil
}

// dockOutput opens or folds the selected command's output: its call's
// in the transcript when it shows there, its tail in the list
// otherwise. On any other line it is the latest call's.
func (m *Model) dockOutput() tea.Cmd {
	d := &m.dock
	r := m.row(d.sel)
	if r.kind != rowCommand {
		return m.toggleOutput()
	}
	c := d.cmds[r.cmd]
	if e, b := m.callCard(c.Call); b != nil {
		return m.toggleCard(e, b)
	}
	d.tails[c.ID] = !d.tails[c.ID]
	return nil
}

// dockKill asks before it stops the selected command: the first key
// names it, the second stops it.
func (m *Model) dockKill(confirm domain.ProcessID) {
	d := &m.dock
	r := m.row(d.sel)
	if r.kind != rowCommand {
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
