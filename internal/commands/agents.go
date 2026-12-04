package commands

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/output"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
)

// AgentsName is the /agents command's name.
const AgentsName Name = "agents"

// AgentsHost is where /agents reads agents and writes to them. Its
// state comes from the bus as it happens, so switching agents is
// instant.
type AgentsHost interface {
	// List summarises every agent; cheap enough for every frame.
	List() []roster.Summary
	// Get returns one agent with its log.
	Get(id domain.AgentID) (roster.Agent, bool)
	// Changed is signalled when anything changes.
	Changed() <-chan struct{}
	// Post writes text into the agent's mailbox, as the user.
	Post(to domain.AgentID, text string) error
	// Diff is the agent's worktree change, if it has one.
	Diff(id domain.AgentID) (domain.DiffStat, bool)
}

// AgentsLayout sizes the agents panel: Rows caps the list, FocusRows
// the focused agent's log when the shell gives no height, and
// OutputRows a tool result's output in the log, which Output cleans.
type AgentsLayout struct {
	Rows       int
	FocusRows  int
	OutputRows int
	Output     output.Options
	// Working is the working line the focus view shows over the input
	// while the agent works.
	Working WorkingLine
}

// WorkingLine is what a view needs to draw the working line: its copy
// (text.json "working"), its motion and the session's effort.
type WorkingLine struct {
	Text   kit.WorkingText
	Motion kit.WorkingMotion
	Effort func() domain.Effort
}

// Agents lists every agent with its status, liveness and layer. Enter
// focuses one: its log streams live (text, thinking on demand, tool
// calls and results, messages), and typing writes to it. With an agent
// argument it opens focused on that agent; with a message too, it only
// sends the message.
func Agents(host AgentsHost, lay AgentsLayout) Command {
	return Func{N: AgentsName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		id := domain.AgentID(inv.Arg(spec, "agent"))
		if text := inv.Arg(spec, "message"); id != "" && text != "" {
			if err := host.Post(id, text); err != nil {
				return Notice{Text: spec.Msg("not_sent", err), Tone: kit.ToneDanger}
			}
			return Notice{Text: spec.Msg("sent_to", id), Tone: kit.ToneMuted}
		}
		if id != "" {
			return FocusView(host, spec, lay, id)
		}
		return Open{View: newAgentsView(host, spec, lay)}
	}}
}

// agentsMode is the panel's level.
type agentsMode uint8

const (
	modeAgents agentsMode = iota
	modeFocus
)

type agentsView struct {
	host AgentsHost
	spec Spec
	lay  AgentsLayout

	mode agentsMode
	// direct is set when the panel opened on one agent: esc closes it.
	direct bool
	all    []roster.Summary
	shown  []roster.Summary
	list   list

	cur      domain.AgentID
	agent    roster.Agent
	thinking bool
	input    []rune
	// scroll is how many lines the log is scrolled up from its end.
	scroll int
	status string
	tone   kit.Tone
	height int
	// now is the clock reading of the last tick, for the working line.
	now time.Time

	stop     chan struct{}
	stopOnce sync.Once
}

func newAgentsView(host AgentsHost, spec Spec, lay AgentsLayout) *agentsView {
	v := &agentsView{host: host, spec: spec, lay: lay, stop: make(chan struct{})}
	v.list.Rows = lay.Rows
	v.reload()
	return v
}

// reload rereads the summaries, and the focused agent's log when it
// changed.
func (v *agentsView) reload() {
	v.all = v.host.List()
	v.shown = v.shown[:0]
	for _, s := range v.all {
		if v.list.filter == "" || strings.Contains(string(s.Agent), v.list.filter) {
			v.shown = append(v.shown, s)
		}
	}
	v.list.N = len(v.shown)
	v.list.Sel = min(v.list.Sel, max(0, v.list.N-1))
	if v.mode != modeFocus {
		return
	}
	for _, s := range v.all {
		if s.Agent == v.cur && s.Version != v.agent.Version {
			v.agent, _ = v.host.Get(v.cur)
		}
	}
}

func (v *agentsView) focus(id domain.AgentID) {
	v.mode, v.cur, v.scroll, v.status = modeFocus, id, 0, ""
	v.agent, _ = v.host.Get(id)
	v.input = v.input[:0]
}

// Tick implements Ticker.
func (v *agentsView) Tick(now time.Time) {
	v.now = now
	v.reload()
}

// Animating implements Animator: the panel is still until news, except
// while the focused agent works and its working line moves.
func (v *agentsView) Animating() bool { return v.lay.Working.Motion.Animate && v.working() }

// working reports whether the focused agent is at work.
func (v *agentsView) working() bool {
	if v.mode != modeFocus {
		return false
	}
	switch v.agent.Status {
	case domain.AgentThinking, domain.AgentWorking, domain.AgentTalking, domain.AgentVerifying:
		return true
	case domain.AgentIdle, domain.AgentDone, domain.AgentFailed:
	}
	return false
}

// Wait implements Waker: it wakes on any change to the agents.
func (v *agentsView) Wait(ctx context.Context) bool {
	select {
	case <-v.stop:
		return false
	default:
	}
	select {
	case <-v.host.Changed():
		return true
	case <-v.stop:
		return false
	case <-ctx.Done():
		return false
	}
}

// Close implements Closer.
func (v *agentsView) Close() { v.stopOnce.Do(func() { close(v.stop) }) }

// Resize implements Sizer.
func (v *agentsView) Resize(_, height int) { v.height = height }

func (v *agentsView) Type(text string) {
	if v.mode == modeFocus {
		v.input = append(v.input, []rune(text)...)
		return
	}
	v.list.typed(text)
	v.reload()
}

func (v *agentsView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if v.mode == modeFocus {
		return v.focusNav(n)
	}
	switch n {
	case NavCancel:
		v.Close()
		return None{}, true
	case NavUp, NavDown:
		v.list.move(n)
	case NavSelect:
		if v.list.Sel < len(v.shown) {
			v.focus(v.shown[v.list.Sel].Agent)
		}
	case NavErase:
		v.list.erase()
		v.reload()
	}
	return nil, false
}

// Page implements Pager: in the list, page the cursor.
func (v *agentsView) Page(p Page) {
	if v.mode == modeAgents {
		v.list.Page(p)
	}
}

// Scroll implements Scroller: the wheel moves the list's cursor.
func (v *agentsView) Scroll(lines int) bool {
	return v.mode == modeAgents && v.list.Scroll(lines)
}

func (v *agentsView) focusNav(n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		if v.direct {
			v.Close()
			return None{}, true
		}
		v.mode, v.status = modeAgents, ""
		v.reload()
	case NavUp:
		v.scroll = min(v.scroll+1, v.logLines())
	case NavDown:
		v.scroll = max(0, v.scroll-1)
	case NavErase:
		if len(v.input) > 0 {
			v.input = v.input[:len(v.input)-1]
		}
	case NavSelect:
		v.send()
	}
	return nil, false
}

// send posts the input to the focused agent; with no input, enter
// shows or hides thinking.
func (v *agentsView) send() {
	text := strings.TrimSpace(string(v.input))
	if text == "" {
		v.thinking = !v.thinking
		return
	}
	if err := v.host.Post(v.cur, text); err != nil {
		v.status, v.tone = v.spec.Msg("not_sent", err), kit.ToneDanger
		return
	}
	v.input, v.scroll = v.input[:0], 0
	v.status, v.tone = v.spec.Msg("sent"), kit.ToneMuted
}

func (v *agentsView) Lines(k *kit.Kit, width int) []string {
	var out []string
	if v.mode == modeFocus {
		out = v.focusLines(k, width)
	} else {
		out = v.listLines(k, width)
	}
	if v.status != "" {
		out = append(out, k.Truncate(k.Paint(v.tone, "  "+v.status), width))
	}
	return out
}

func (v *agentsView) listLines(k *kit.Kit, width int) []string {
	head := k.Truncate(panelHead(k, v.spec, width)+v.list.position(k), width)
	if v.list.filter != "" {
		head = k.Truncate(head+" "+k.Paint(kit.ToneText, v.list.filter), width)
	}
	out := []string{head}
	if len(v.shown) == 0 {
		return append(out, k.Paint(kit.ToneMuted, "  "+v.spec.Msg("empty")))
	}
	rows := make([][]cell, len(v.shown))
	for i, s := range v.shown {
		status := s.Status.String()
		live := s.Liveness.String()
		layer := string(s.Layer)
		rows[i] = []cell{
			{string(s.Agent), k.Paint(kit.ToneStrong, string(s.Agent))},
			{" " + status + " ", k.Chip(status, statusVariant(s.Status))},
			{live, k.Paint(livenessTone(s.Liveness), live)},
			{layer, k.Paint(kit.ToneMuted, layer)},
			{s.Note, k.Paint(kit.ToneMuted, s.Note)},
		}
	}
	return append(out, table(k, rows, &v.list, width)...)
}

// focusLines are the focused agent's header, its log's tail and the
// input line.
func (v *agentsView) focusLines(k *kit.Kit, width int) []string {
	a := v.agent
	g := k.Glyphs()
	head := k.Paint(kit.TonePrimary, g.Section) + " " + k.Paint(kit.ToneStrong, string(a.Agent)) + " " +
		k.Chip(a.Status.String(), statusVariant(a.Status)) + " " +
		k.Join(kit.ToneMuted, k.Paint(livenessTone(a.Liveness), a.Liveness.String()), string(a.Layer), a.Category)
	if stat, ok := v.host.Diff(a.Agent); ok {
		head += " " + counts(k, stat.Added, stat.Deleted, false)
	}
	out := []string{k.Truncate(head, width), k.Truncate(k.Paint(kit.ToneMuted, v.focusHint()), width)}

	body := v.entryLines(k, width)
	rows := v.bodyRows()
	end := max(min(rows, len(body)), len(body)-v.scroll)
	out = append(out, body[max(0, end-rows):end]...)
	if line, ok := v.workingLine(k, width); ok {
		out = append(out, line)
	}
	prompt := k.Paint(kit.TonePrimary, g.Cursor) + " "
	if len(v.input) == 0 {
		return append(out, prompt+k.Paint(kit.ToneDim, v.spec.Msg("placeholder", a.Agent)))
	}
	return append(out, k.Truncate(prompt+k.Paint(kit.ToneText, string(v.input))+k.Caret(true), width))
}

// focusHint is the line under the header: its keys, and whether
// thinking shows.
func (v *agentsView) focusHint() string {
	if v.thinking {
		return v.spec.Msg("focus_hint_thinking")
	}
	return v.spec.Msg("focus_hint")
}

// logLines bounds how far the log scrolls: its lines unwrapped, which
// is at most what it renders to.
func (v *agentsView) logLines() int {
	n := 0
	for _, e := range v.agent.Entries {
		n += 1 + strings.Count(e.Text, "\n")
	}
	return n
}

// focusChrome is the header, hint, input and status rows around the
// log.
const focusChrome = 4

// bodyRows is how many log lines fit, with the working line while the
// agent works.
func (v *agentsView) bodyRows() int {
	chrome := focusChrome
	if v.working() {
		chrome++
	}
	if v.height > chrome {
		return v.height - chrome
	}
	return max(1, v.lay.FocusRows)
}

// verbHash mixes an agent's name into the index of its verb.
const verbHash = 31

// workingLine is the focused agent's working line, the same as a live
// turn's: its verb is picked by the agent's name, so it stays put, and
// its counts are the agent's metered usage.
func (v *agentsView) workingLine(k *kit.Kit, width int) (string, bool) {
	w := v.lay.Working
	a := v.agent
	if !v.working() || len(w.Text.Verbs) == 0 {
		return "", false
	}
	verb := 0
	for _, r := range a.Agent {
		verb = (verb*verbHash + int(r)) % len(w.Text.Verbs)
	}
	u := a.Usage
	return k.WorkingLine(kit.Working{
		Verb: w.Text.Verbs[verb], Elapsed: max(0, v.now.Sub(a.Started)),
		In: u.InputTokens, Cached: u.CachedInputTokens, Out: u.OutputTokens, Thinking: u.ThinkingTokens,
		State: v.agentState(),
	}, w.Motion, w.Text, width), true
}

// agentState is the phrase for what the focused agent does now, read
// from its log: tool calls without results run; text last is writing.
func (v *agentsView) agentState() string {
	t := v.lay.Working.Text
	running, name := 0, domain.ToolName("")
	last := roster.KindStatus
	for _, e := range v.agent.Entries {
		switch e.Kind {
		case roster.KindTool:
			running, name = running+1, e.Tool
		case roster.KindResult:
			running = max(0, running-1)
		case roster.KindText, roster.KindThinking, roster.KindStatus, roster.KindSaid, roster.KindMail:
		}
		last = e.Kind
	}
	switch {
	case running == 1:
		return fmt.Sprintf(t.StateRunning, name)
	case running > 1:
		return fmt.Sprintf(t.StateRunningMany, running)
	case last == roster.KindText:
		return t.StateWriting
	}
	var effort domain.Effort
	if v.lay.Working.Effort != nil {
		effort = v.lay.Working.Effort()
	}
	return fmt.Sprintf(t.StateThinking, effort)
}

// entryLines renders the focused agent's log.
func (v *agentsView) entryLines(k *kit.Kit, width int) []string {
	g := k.Glyphs()
	gutter := k.Paint(kit.ToneDim, g.Box.Vertical) + " "
	var out []string
	for _, e := range v.agent.Entries {
		switch e.Kind {
		case roster.KindText:
			out = append(out, k.Wrap(e.Text, width, kit.ToneText, "", "")...)
		case roster.KindThinking:
			if v.thinking {
				out = append(out, k.Wrap(e.Text, width, kit.ToneThinking, gutter, gutter)...)
			}
		case roster.KindTool:
			line := k.Paint(kit.TonePrimary, g.Bullet) + " " + k.Paint(kit.ToneStrong, string(e.Tool))
			if e.Text != "" {
				line += " " + k.Paint(kit.ToneMuted, e.Text)
			}
			out = append(out, k.Truncate(line, width))
		case roster.KindResult:
			out = append(out, v.resultLines(k, e, width)...)
		case roster.KindStatus:
			line := k.Paint(kit.TonePrimary, g.Section) + " " + k.Paint(kit.ToneMuted, e.Status.String())
			if e.Text != "" {
				line += " " + k.Paint(kit.ToneDim, e.Text)
			}
			out = append(out, k.Truncate(line, width))
		case roster.KindSaid:
			out = append(out, v.message(k, width, v.spec.Msg("said", peer(e.Peer, v.spec)), e.Text)...)
		case roster.KindMail:
			out = append(out, v.message(k, width, v.spec.Msg("heard", peer(e.Peer, v.spec)), e.Text)...)
		}
	}
	return out
}

// resultLines render a tool result's output through the shared output
// component, as the transcript and the thread list show it: its last
// lines after the result's mark, a failure's in the error style.
func (v *agentsView) resultLines(k *kit.Kit, e roster.Entry, width int) []string {
	g := k.Glyphs()
	mark, tone := g.Check, kit.ToneSuccess
	var stderr []domain.Span
	if e.Failed {
		mark, tone = g.Cross, kit.ToneDanger
		stderr = []domain.Span{{To: len(e.Text)}}
	}
	lead := "  " + k.Paint(tone, mark) + " "
	opts := v.lay.Output
	opts.Ellipsis = g.Ellipsis
	lines := output.Tail(e.Text, stderr, max(1, v.lay.OutputRows), opts)
	shape := output.Shape{Lead: lead, Indent: strings.Repeat(" ", kit.Width(lead))}
	if hidden := output.Count(e.Text) - len(lines); hidden > 0 {
		more := "more"
		if hidden == 1 {
			more = "more_one"
		}
		shape.More, shape.Above = v.spec.Msg(more, hidden), true
	}
	return output.Render(k, lines, width, shape)
}

// message renders a message with its label: who it is to or from.
func (v *agentsView) message(k *kit.Kit, width int, label, text string) []string {
	lead := k.Paint(kit.TonePrimary, k.Glyphs().Arrow) + " " + k.Paint(kit.ToneStrong, label) + " "
	return k.Wrap(text, width, kit.ToneText, lead, strings.Repeat(" ", kit.Width(lead)))
}

// peer names the other side of a message: the user, everyone (a
// verdict has no addressee) or an agent.
func peer(id domain.AgentID, spec Spec) string {
	switch id {
	case domain.You:
		return spec.Msg("you")
	case domain.Runs:
		// A run's report goes by its sender's ID.
	case "":
		return spec.Msg("everyone")
	}
	return string(id)
}

func statusVariant(s domain.AgentStatus) kit.Variant {
	if s.Terminal() {
		return kit.Outline
	}
	return kit.Filled
}

func livenessTone(l domain.Liveness) kit.Tone {
	switch l {
	case domain.Live:
		return kit.ToneMuted
	case domain.Stale:
		return kit.ToneDanger
	case domain.Reaped:
		return kit.ToneDim
	}
	return kit.ToneMuted
}

// FocusView opens the live focus view of agent id in host directly, as
// /agents <agent> does with the live roster: esc closes it.
func FocusView(host AgentsHost, spec Spec, lay AgentsLayout, id domain.AgentID) Outcome {
	if _, ok := host.Get(id); !ok {
		return Notice{Text: spec.Msg("unknown", id), Tone: kit.ToneDanger}
	}
	v := newAgentsView(host, spec, lay)
	v.focus(id)
	v.direct = true
	return Open{View: v}
}

// Focus returns the outcome that opens /agents on agent, for other
// views (the world) to hand over to.
func Focus(ctx context.Context, s *Set, agent domain.AgentID) Outcome {
	out, err := s.Run(ctx, fmt.Sprintf("%s%s %s", Prefix, AgentsName, agent))
	if err != nil {
		return Notice{Text: err.Error(), Tone: kit.ToneDanger}
	}
	return out
}
