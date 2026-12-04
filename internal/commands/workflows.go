package commands

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
)

// WorkflowsName is the /workflows command's name.
const WorkflowsName Name = "workflows"

// RunScene is one swarm run's world: a Scene that can select an agent
// by ID and says how many lines it renders in a height.
type RunScene interface {
	Scene
	Pick(id domain.AgentID)
	Height(height int) int
}

// Swarms is what /workflows shows: the session's swarm runs, each run's
// agents read a window at a time, a world per run, and the focus view.
type Swarms interface {
	// Runs lists every run, oldest first, with its counts.
	Runs() []roster.Run
	// RunAgents returns at most limit of run's agents from offset on,
	// and how many it has.
	RunAgents(run domain.RunID, offset, limit int) ([]roster.Summary, int)
	// Changed is signalled when anything changes.
	Changed() <-chan struct{}
	// Scene opens run's world.
	Scene(run domain.RunID) (RunScene, error)
	// Focus opens the live focus view of agent.
	Focus(ctx context.Context, agent domain.AgentID) Outcome
	// Tick advances swarms with a clock of their own (a demo), and
	// Running reports whether they have more to play; live swarms do
	// neither.
	Tick(now time.Time)
	Running() bool
	Close()
}

// WorkflowsHost opens the live swarms, or a demo of runs swarms of
// agents agents each.
type WorkflowsHost interface {
	Live() (Swarms, error)
	Demo(agents, runs int) (Swarms, error)
}

// WorkflowsLayout sizes /workflows (config ui.workflows) and names the
// key that opens the swarm selector (keymap.json, "views").
type WorkflowsLayout struct {
	SideMinWidth  int
	ListRatio     float64
	ListMinRows   int
	SelectorWidth int
	SwarmsKey     string
	// Agents bounds the demo's agents per run, Runs its runs.
	Agents, Runs DemoLimits
}

// Workflows opens the full swarm screen: the selected run's world and
// a scrollable list of its agents, a selector between runs, and the
// focus view of any agent.
func Workflows(host WorkflowsHost, lay WorkflowsLayout) Command {
	return Func{N: WorkflowsName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		var (
			src Swarms
			err error
		)
		if inv.Arg(spec, "mode") == worldDemo {
			agents, ok := demoSize(spec, inv, "agents", lay.Agents)
			if !ok {
				return Notice{Text: spec.Msg("limit", lay.Agents.Max), Tone: kit.ToneDanger}
			}
			runs, ok := demoSize(spec, inv, "runs", lay.Runs)
			if !ok {
				return Notice{Text: spec.Msg("runs_limit", lay.Runs.Max), Tone: kit.ToneDanger}
			}
			src, err = host.Demo(agents, runs)
		} else {
			src, err = host.Live()
		}
		if err != nil {
			return Notice{Text: spec.Msg("failed", err), Tone: kit.ToneDanger}
		}
		v := &workflowsView{src: src, spec: spec, lay: lay, stop: make(chan struct{})}
		v.reload()
		return Open{View: v}
	}}
}

// demoSize reads a demo's size argument, or its default, and checks it.
func demoSize(spec Spec, inv Invocation, name string, limits DemoLimits) (int, bool) {
	n := limits.Default
	if inv.Arg(spec, name) != "" {
		n = inv.Number(spec, name)
	}
	return n, n >= 1 && n <= limits.Max
}

// Rows of /workflows around its body: the title line and the key hint.
const workflowsChrome = 2

// workflowsView is the /workflows screen. Up and down (and the pages,
// the wheel) move through the selected run's agents, which the world
// highlights; enter steps into an agent's focus view, and esc there
// comes back. The swarms key opens the selector, which takes the keys
// until enter picks a run or esc closes it.
type workflowsView struct {
	src  Swarms
	spec Spec
	lay  WorkflowsLayout

	runs  []roster.Run
	run   domain.RunID
	scene RunScene
	// list is the cursor over the run's agents; rows are the ones it
	// shows, the first of them at index first.
	list  list
	rows  []roster.Summary
	first int

	selector bool
	pick     kit.Cursor

	// child is the focus view stepped into, if any.
	child View

	width, height int
	now           time.Time
	status        string

	stop     chan struct{}
	stopOnce sync.Once
}

// layout is where the parts go for the current size.
type workflowsLayout struct {
	side           bool
	worldW, worldH int
	listW, listH   int
}

func (v *workflowsView) layout() workflowsLayout {
	body := max(0, v.height-workflowsChrome)
	if v.width >= v.lay.SideMinWidth {
		listW := int(float64(v.width) * v.lay.ListRatio)
		return workflowsLayout{side: true, worldW: v.width - listW - 1, worldH: body, listW: listW, listH: body}
	}
	worldH := max(0, body-v.lay.ListMinRows)
	if v.scene != nil {
		worldH = v.scene.Height(worldH)
	}
	return workflowsLayout{worldW: v.width, worldH: worldH, listW: v.width, listH: max(0, body-worldH)}
}

// reload rereads the runs, switches scenes when the selected run went
// away, and reads the window of agents the list shows.
func (v *workflowsView) reload() {
	v.runs = v.src.Runs()
	if len(v.runs) == 0 {
		v.setRun("")
		return
	}
	if !slices.ContainsFunc(v.runs, func(r roster.Run) bool { return r.Run == v.run }) {
		v.setRun(v.latest())
	}
	v.fetch()
}

// latest is the newest run still going, or the newest one.
func (v *workflowsView) latest() domain.RunID {
	for i := len(v.runs) - 1; i >= 0; i-- {
		if !v.runs[i].Status.Terminal() {
			return v.runs[i].Run
		}
	}
	return v.runs[len(v.runs)-1].Run
}

// setRun shows run: its world, and its list from the top.
func (v *workflowsView) setRun(id domain.RunID) {
	if id == v.run && (v.scene != nil || id == "") {
		return
	}
	if v.scene != nil {
		v.scene.Close()
		v.scene = nil
	}
	v.run, v.list.Sel, v.rows, v.status = id, 0, nil, ""
	if id == "" {
		return
	}
	scene, err := v.src.Scene(id)
	if err != nil {
		v.status = v.spec.Msg("failed", err)
		return
	}
	v.scene = scene
	v.resizeScene()
}

// fetch reads the agents the list shows, then highlights the selected
// one in the world.
func (v *workflowsView) fetch() {
	_, total := v.src.RunAgents(v.run, 0, 0)
	v.list.N = total
	// The column header takes a line, and the position another when
	// the agents overflow.
	v.list.Rows = max(1, v.layout().listH-1)
	if v.list.Overflows() {
		v.list.Rows = max(1, v.list.Rows-1)
	}
	v.list.Clamp()
	first, last := v.list.Window()
	v.rows, _ = v.src.RunAgents(v.run, first, last-first)
	v.first = first
	if id := v.selected(); id != "" && v.scene != nil {
		v.scene.Pick(id)
	}
}

// selected is the agent under the cursor.
func (v *workflowsView) selected() domain.AgentID {
	if i := v.list.Sel - v.first; i >= 0 && i < len(v.rows) {
		return v.rows[i].Agent
	}
	return ""
}

func (v *workflowsView) resizeScene() {
	if v.scene != nil && v.width > 0 {
		l := v.layout()
		v.scene.Resize(l.worldW, l.worldH)
	}
}

// Resize implements Sizer.
func (v *workflowsView) Resize(width, height int) {
	v.width, v.height = width, height
	v.resizeScene()
	if s, ok := v.child.(Sizer); ok {
		s.Resize(width, height)
	}
	v.fetch()
}

// Tick implements Ticker.
func (v *workflowsView) Tick(now time.Time) {
	v.now = now
	v.src.Tick(now)
	if t, ok := v.child.(Ticker); ok {
		t.Tick(now)
	}
	v.reload()
	if v.scene != nil {
		v.scene.Tick(now)
	}
}

// Animating implements Animator: while the world moves or a demo plays.
func (v *workflowsView) Animating() bool {
	return v.src.Running() || (v.child == nil && v.scene != nil && v.scene.Animating())
}

// Wait implements Waker: it wakes on any change to the swarms.
func (v *workflowsView) Wait(ctx context.Context) bool {
	select {
	case <-v.src.Changed():
		return true
	case <-v.stop:
		return false
	case <-ctx.Done():
		return false
	}
}

// Close implements Closer.
func (v *workflowsView) Close() {
	v.stopOnce.Do(func() {
		close(v.stop)
		v.closeChild()
		if v.scene != nil {
			v.scene.Close()
		}
		v.src.Close()
	})
}

func (v *workflowsView) closeChild() {
	if c, ok := v.child.(Closer); ok {
		c.Close()
	}
	v.child = nil
}

// Act implements Actor: the swarms key opens and closes the selector,
// when there is more than one run to choose from.
func (v *workflowsView) Act(a ViewAction) bool {
	if v.child != nil || a != ViewSwarms {
		return false
	}
	if v.selector {
		v.selector = false
		return true
	}
	if len(v.runs) < 2 {
		return true
	}
	v.selector = true
	v.pick = kit.Cursor{N: len(v.runs), Sel: slices.IndexFunc(v.runs, func(r roster.Run) bool { return r.Run == v.run })}
	v.pick.Clamp()
	return true
}

func (v *workflowsView) Type(text string) {
	if v.child != nil {
		v.child.Type(text)
	}
}

func (v *workflowsView) Nav(ctx context.Context, n Nav) (Outcome, bool) {
	switch {
	case v.child != nil:
		if _, done := v.child.Nav(ctx, n); done {
			v.closeChild()
			v.reload()
		}
		return nil, false
	case v.selector:
		v.selectorNav(n)
		return nil, false
	}
	switch n {
	case NavUp, NavDown:
		v.list.move(n)
		v.fetch()
	case NavSelect:
		v.enter(ctx)
	case NavCancel:
		v.Close()
		return None{}, true
	case NavErase:
	}
	return nil, false
}

func (v *workflowsView) selectorNav(n Nav) {
	switch n {
	case NavUp:
		v.pick.Step(-1)
	case NavDown:
		v.pick.Step(1)
	case NavSelect:
		v.choose(v.pick.Sel)
	case NavCancel:
		v.selector = false
	case NavErase:
	}
}

// choose shows run i and closes the selector.
func (v *workflowsView) choose(i int) {
	if i >= 0 && i < len(v.runs) {
		v.setRun(v.runs[i].Run)
		v.fetch()
	}
	v.selector = false
}

// enter steps into the selected agent's focus view.
func (v *workflowsView) enter(ctx context.Context) {
	id := v.selected()
	if id == "" {
		return
	}
	switch out := v.src.Focus(ctx, id).(type) {
	case Open:
		v.child, v.status = out.View, ""
		if s, ok := v.child.(Sizer); ok {
			s.Resize(v.width, v.height)
		}
	case Notice:
		v.status = out.Text
	}
}

// Page implements Pager.
func (v *workflowsView) Page(p Page) {
	switch {
	case v.child != nil:
		if pg, ok := v.child.(Pager); ok {
			pg.Page(p)
		}
	case v.selector:
		p.Move(&v.pick)
	default:
		v.list.Page(p)
		v.fetch()
	}
}

// Scroll implements Scroller: the wheel moves the cursor.
func (v *workflowsView) Scroll(lines int) bool {
	switch {
	case v.child != nil:
		s, ok := v.child.(Scroller)
		return ok && s.Scroll(lines)
	case v.selector:
		return v.pick.Jump(lines)
	}
	used := v.list.Scroll(lines)
	v.fetch()
	return used
}

// selectorTop is the first selector line that is a run: under the
// window's top border, header and rule, on the line after the title.
const selectorTop = 1 + 3

// Click implements Clicker: a click selects the agent or run on its
// line, and a click on the selected one opens it.
func (v *workflowsView) Click(ctx context.Context, line int) (Outcome, bool) {
	if v.child != nil {
		if c, ok := v.child.(Clicker); ok {
			if _, done := c.Click(ctx, line); done {
				v.closeChild()
			}
		}
		return nil, false
	}
	if v.selector {
		if i := line - selectorTop; i >= 0 && i < len(v.runs) {
			if i == v.pick.Sel {
				v.choose(i)
			} else {
				v.pick.Sel = i
			}
		}
		return nil, false
	}
	top := v.listTop()
	if i := v.first + line - top; line >= top && i < v.first+len(v.rows) {
		if i == v.list.Sel {
			v.enter(ctx)
		} else {
			v.list.Sel = i
			v.fetch()
		}
	}
	return nil, false
}

// listTop is the view line of the list's first agent row: under the
// title, the world (when the list is below it) and the column header.
func (v *workflowsView) listTop() int {
	l := v.layout()
	if l.side {
		return 2
	}
	return 2 + l.worldH
}

func (v *workflowsView) Lines(k *kit.Kit, width int) []string {
	if v.child != nil {
		return v.child.Lines(k, width)
	}
	if len(v.runs) == 0 {
		return []string{
			panelHead(k, v.spec, width), "",
			k.Truncate("  "+k.Paint(kit.ToneText, v.spec.Msg("empty")), width),
			k.Truncate("  "+k.Paint(kit.ToneMuted, v.spec.Msg("empty_hint")), width),
		}
	}
	l := v.layout()
	list := v.listLines(k, l.listW, l.listH)
	var body []string
	if l.side {
		world := v.worldLines(k, l.worldW, l.worldH)
		sep := k.Paint(kit.ToneDim, k.Glyphs().Box.Vertical)
		body = make([]string, 0, l.listH)
		for i := range l.listH {
			left, right := "", ""
			if i < len(world) {
				left = world[i]
			}
			if i < len(list) {
				right = list[i]
			}
			body = append(body, pad(k.Truncate(left, l.worldW), l.worldW)+sep+right)
		}
	} else {
		body = append(v.worldLines(k, l.worldW, l.worldH), list...)
	}
	if v.selector {
		body = overlay(body, v.selectorLines(k, width), width)
	}
	out := append([]string{v.head(k, width)}, body...)
	return append(out, k.Truncate(k.Paint(kit.ToneMuted, "  "+v.hint()), width))
}

// worldLines are the world's lines, exactly height of them.
func (v *workflowsView) worldLines(k *kit.Kit, width, height int) []string {
	var out []string
	if v.scene != nil {
		out = v.scene.Lines(k, width, height)
	}
	out = out[:min(len(out), height)]
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

// hint is the key hint under the screen; it names the swarms key when
// there is a choice of runs.
func (v *workflowsView) hint() string {
	if v.status != "" {
		return v.status
	}
	switch {
	case v.selector:
		return v.spec.Msg("selector_hint")
	case len(v.runs) > 1:
		return v.spec.Msg("hint_runs", v.lay.SwarmsKey)
	}
	return v.spec.Msg("hint")
}

// head is the title line: the run's label, status and counts.
func (v *workflowsView) head(k *kit.Kit, width int) string {
	r, ok := v.current()
	if !ok {
		return panelHead(k, v.spec, width)
	}
	g := k.Glyphs()
	line := k.Paint(kit.TonePrimary, g.Section) + " " + k.Paint(kit.ToneStrong, v.spec.Msg("title")) + " " +
		k.Paint(kit.ToneText, r.Label) + " " + k.Chip(r.Status.String(), runVariant(r.Status)) + " " +
		k.Join(kit.ToneMuted, v.counts(r), kit.Ago(r.Elapsed(v.now)), r.Cost.String())
	if len(v.runs) > 1 {
		i := slices.IndexFunc(v.runs, func(x roster.Run) bool { return x.Run == r.Run })
		line += " " + k.Paint(kit.ToneDim, v.spec.Msg("run_of", i+1, len(v.runs)))
	}
	return k.Truncate(line, width)
}

func (v *workflowsView) current() (roster.Run, bool) {
	i := slices.IndexFunc(v.runs, func(r roster.Run) bool { return r.Run == v.run })
	if i < 0 {
		return roster.Run{}, false
	}
	return v.runs[i], true
}

// counts says how a run's agents stand.
func (v *workflowsView) counts(r roster.Run) string {
	return v.spec.Msg("counts", r.Agents, r.Active, r.Done, r.Failed)
}

func runVariant(s domain.RunStatus) kit.Variant {
	if s.Terminal() {
		return kit.Outline
	}
	return kit.Filled
}

// listLines are the column header, then the agents the list shows,
// at most height lines.
func (v *workflowsView) listLines(k *kit.Kit, width, height int) []string {
	if height <= 0 {
		return nil
	}
	head := []cell{
		{v.spec.Msg("col_agent"), ""},
		{v.spec.Msg("col_layer"), ""},
		{v.spec.Msg("col_status"), ""},
		{v.spec.Msg("col_live"), ""},
		{v.spec.Msg("col_time"), ""},
		{v.spec.Msg("col_tokens"), ""},
		{v.spec.Msg("col_cost"), ""},
		{v.spec.Msg("col_doing"), ""},
	}
	rows := make([][]cell, 0, len(v.rows)+1)
	rows = append(rows, head)
	for _, s := range v.rows {
		rows = append(rows, v.agentRow(k, s))
	}
	widths := widthsOf(rows)
	indent := pad("", kit.Width(k.Glyphs().Select)+1)
	plain := make([]string, len(head))
	for i, c := range head {
		plain[i] = pad(c.plain, widths[i])
	}
	header := k.Truncate(indent+k.Paint(kit.ToneDim, strings.Join(plain, colGap)), width)
	if len(v.rows) == 0 {
		return []string{header, k.Truncate("  "+k.Paint(kit.ToneMuted, v.spec.Msg("no_agents")), width)}
	}
	out := append([]string{header}, grid(k, rows[1:], widths, v.list.Sel-v.first, width)...)
	if pos := k.Position(v.list.Cursor); pos != "" && len(out) < height {
		out = append(out, k.Truncate(indent+k.Paint(kit.ToneDim, pos), width))
	}
	return out[:min(len(out), height)]
}

// agentRow is one agent's cells.
func (v *workflowsView) agentRow(k *kit.Kit, s roster.Summary) []cell {
	mark, tone := agentMark(k, s.Status)
	name := string(s.Agent)
	if s.Step != "" {
		name = string(s.Step)
	}
	status, live := s.Status.String(), s.Liveness.String()
	elapsed, tokens, cost := kit.Ago(s.Elapsed(v.now)), kit.Count(s.Tokens), s.Cost.String()
	doing := s.Activity
	if doing == "" {
		doing = s.Note
	}
	return []cell{
		{mark + " " + name, k.Paint(tone, mark) + " " + k.Paint(kit.ToneStrong, name)},
		{string(s.Layer), k.Paint(kit.ToneMuted, string(s.Layer))},
		{" " + status + " ", k.Chip(status, statusVariant(s.Status))},
		{live, k.Paint(livenessTone(s.Liveness), live)},
		{elapsed, k.Paint(kit.ToneMuted, elapsed)},
		{tokens, k.Paint(kit.ToneMuted, tokens)},
		{cost, k.Paint(kit.ToneMuted, cost)},
		{doing, k.Paint(kit.ToneText, doing)},
	}
}

// agentMark is a status's glyph and tone.
func agentMark(k *kit.Kit, s domain.AgentStatus) (string, kit.Tone) {
	g := k.Glyphs()
	switch s {
	case domain.AgentDone:
		return g.Check, kit.ToneSuccess
	case domain.AgentFailed:
		return g.Cross, kit.ToneDanger
	case domain.AgentIdle:
		return g.Section, kit.ToneDim
	case domain.AgentThinking, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
		return g.Bullet, kit.TonePrimary
	}
	return g.Section, kit.ToneDim
}

// selectorLines are the swarm selector: a window listing every run.
func (v *workflowsView) selectorLines(k *kit.Kit, width int) []string {
	w := min(width, v.lay.SelectorWidth)
	rows := make([][]cell, len(v.runs))
	for i, r := range v.runs {
		status := r.Status.String()
		elapsed := kit.Ago(r.Elapsed(v.now))
		counts := v.spec.Msg("selector_counts", r.Agents, r.Active, r.Failed)
		rows[i] = []cell{
			{r.Label, k.Paint(kit.ToneStrong, r.Label)},
			{" " + status + " ", k.Chip(status, runVariant(r.Status))},
			{counts, k.Paint(kit.ToneMuted, counts)},
			{elapsed, k.Paint(kit.ToneMuted, elapsed)},
		}
	}
	inner := w - selectorFrame
	body := grid(k, rows, widthsOf(rows), v.pick.Sel, inner)
	for i, l := range body {
		body[i] = k.Truncate(l, inner)
	}
	return splitLines(k.Window(v.spec.Msg("selector_title", len(v.runs)), strings.Join(body, "\n"), w))
}

// selectorFrame is the cells the window's frame and padding take.
const selectorFrame = 3

// overlay draws top over the first lines of body, keeping what lies to
// the right of it, so the selector shows on top of the screen.
func overlay(body, top []string, width int) []string {
	out := slices.Clone(body)
	for i, t := range top {
		if i >= len(out) {
			break
		}
		w := kit.Width(t)
		out[i] = t + ansi.Cut(out[i], w, width)
	}
	return out
}
