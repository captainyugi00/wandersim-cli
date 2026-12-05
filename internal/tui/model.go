package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/markdown"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Info is what the header and status bar show. The owner sends it as an
// InfoMsg whenever it changes.
type Info struct {
	Model   string
	Session string
	// Goal is the session's goal; the header shows it in place of the
	// session's name.
	Goal   string
	Effort domain.Effort
	Usage  domain.Usage
	Cost   domain.Micros
	// Context is the fraction of the model's context window in use.
	Context float64
	// NoKey is set while the wandersim API should answer but no API key
	// is set, so no turn runs; a banner points at /login.
	NoKey bool
	// Backend is which provider answers: the mock shows a MOCK marker in
	// the header and the status bar. Key is the API key, which only
	// ever shows redacted.
	Backend Backend
	Key     domain.APIKey
	// Asks are the tool effects that ask before they run: nil hides
	// them, empty says nothing asks.
	Asks []domain.ToolEffect
	// Theme is the theme in use.
	Theme string
	// Workspace is the workspace directory's name; Branch its git branch.
	Workspace string
	Branch    string
	// Swarms, Agents and Commands count what our agents are running.
	Swarms, Agents, Commands int
}

// InfoMsg replaces the header and status information.
type InfoMsg Info

// UpdateMsg reports a newer release; the status bar shows a hint.
// Installed says it was already installed in the background.
type UpdateMsg struct {
	Version   string
	Installed bool
}

// SetupMsg reports the background provisioning of the sidecar's Python
// environment: each stage as it starts, or that it failed. The status
// bar follows it until it is done.
type SetupMsg struct {
	Stage  domain.SetupStage
	Failed bool
}

// BrowserSetupMsg reports the background install of obscura: each stage
// as it starts, or that it failed. The status bar follows it until it
// is done.
type BrowserSetupMsg struct {
	Stage  domain.BrowserStage
	Failed bool
}

// AppendMsg adds an entry to the transcript.
type AppendMsg struct{ Entry Entry }

// RefreshMsg asks for a redraw after a live entry changed.
type RefreshMsg struct{}

// Options configures the shell.
type Options struct {
	Kit  *kit.Kit
	UI   config.UI
	Keys Keymap
	Text Text
	// Outputs are the tools whose output shows under their calls.
	Outputs Outputs
	// Links are the wandersim pages the API error guidance points at.
	Links config.Links
	// KeyEnv is the environment variable that holds the API key
	// (api.key_env), which the no-key banner and card name.
	KeyEnv string
	// Runner answers submitted prompts. Without one, prompts are only
	// echoed into the transcript.
	Runner Runner
	// Info is read after every turn to refresh the header and status bar.
	Info func() Info
	// Context parents every turn; cancelling it stops them.
	Context context.Context
	// Commands are the slash commands; nil sends "/..." as a prompt.
	Commands *commands.Set
	// Prompts brings permission questions from turns into the shell.
	Prompts *Prompts
	// Markdown renders answers; nil renders them without highlighting.
	Markdown *markdown.Renderer
	// Pages brings browser actions to the live page view.
	Pages *PageFeed
	// Editor is the command line that edits a file, which is appended.
	Editor []string
	// Dock feeds the thread list under the mode line; nil hides it.
	Dock DockSource
	// World opens the world panel's scenes for the runs the dock lists;
	// nil shows no panel.
	World WorldSource
	// Reports bring the reports of runs the main agent did not wait
	// for; with WakeOnReport (swarm.wake_on_report) an idle agent gets a
	// turn on one as soon as it waits.
	Reports      Reports
	WakeOnReport bool
	// Hero makes the site's animated wordmark shown above the welcome
	// lines of an empty session; nil shows none.
	Hero func() *wordmark.Hero
	// Warnings are shown once, under the welcome line.
	Warnings []string
	// Now is the clock for motion; nil means time.Now.
	Now func() time.Time
	// Pick returns a random index below n, such as the working line's
	// verb for a turn; nil means math/rand. Tests make it fixed.
	Pick func(n int) int
	// After delivers msg after d; nil means tea.Tick. Tests make it
	// immediate.
	After func(d time.Duration, msg tea.Msg) tea.Cmd
}

func (o Options) context() context.Context {
	if o.Context == nil {
		return context.Background()
	}
	return o.Context
}

func (o Options) now() time.Time {
	if o.Now == nil {
		return time.Now()
	}
	return o.Now()
}

func (o Options) after(d time.Duration, msg tea.Msg) tea.Cmd {
	if o.After != nil {
		return o.After(d, msg)
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// Model is the shell's root Bubble Tea model.
type Model struct {
	opts       Options
	width      int
	height     int
	editor     Editor
	transcript Transcript
	info       Info
	// update is the newer release the status bar points at, if any.
	update UpdateMsg
	// setup is the sidecar provisioning in progress, nil when none is.
	setup *SetupMsg
	// browser is the obscura install in progress, nil when none is.
	browser *BrowserSetupMsg
	history []string
	// recall is the history index shown in the prompt; len(history)
	// means the live draft.
	recall  int
	draft   string
	caretOn bool
	// blink invalidates stale caret ticks after the caret is reset.
	blink int

	palette palette
	// queue holds prompts sent while a turn runs.
	queue queue
	// panel is the view a command opened, if any; waking is set while a
	// still panel's Wait runs.
	panel  commands.View
	waking bool

	showThinking bool
	turn         *turn
	// asides are side streams, such as /btw, running beside the turn.
	asides  []*turn
	turnSeq int
	// failed is the stream that last failed, for retry.
	failed source
	// loop is the running /loop, if any; loopGen numbers loops.
	loop     *loop
	loopGen  int
	animated []*LiveEntry
	ticking  bool
	animGen  int
	// dock is the thread list under the mode line.
	dock dock
	// world is the running swarm's world above the prompt.
	world worldPanel
	// page is the live page view.
	page pageView
	// hero is the welcome screen's wordmark, if any.
	hero *heroEntry
}

// Fixed rows around the transcript: header, rule, rule, status bar.
const chromeRows = 4

// headerGap is the least space kept around the header's center part.
const headerGap = 4

// New returns a shell model.
func New(opts Options) *Model {
	m := &Model{opts: opts, caretOn: true, showThinking: opts.UI.ShowThinking}
	m.world.hidden = !opts.UI.WorldPanel.Show
	m.transcript.gap = opts.UI.Layout.EntryGap
	if opts.Info != nil {
		m.info = opts.Info()
	}
	m.welcome()
	for _, w := range opts.Warnings {
		m.transcript.Append(&NoticeEntry{Text: w, Tone: kit.ToneDanger})
	}
	return m
}

// welcome greets the user, warning that nothing runs until /login when
// no key is set.
func (m *Model) welcome() {
	if m.hero = m.newHero(); m.hero != nil {
		m.transcript.Append(m.hero)
	}
	m.transcript.Append(&NoticeEntry{Text: m.opts.Text.Welcome, Tone: kit.ToneMuted})
	if m.info.NoKey {
		text := fmt.Sprintf(m.opts.Text.WelcomeLogin, m.opts.KeyEnv, m.opts.Links.SignUp)
		m.transcript.Append(&NoticeEntry{Text: text, Tone: kit.ToneDanger})
	}
}

type caretTick struct{ gen int }

// Init starts the caret blink and the hero's ticks.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.tick(), m.listenPages(), m.watchDock(), m.heroTicks(), m.watchReports())
}

// heroTicks starts the animation ticks for a moving hero.
func (m *Model) heroTicks() tea.Cmd {
	if m.hero == nil || m.hero.frozen {
		return nil
	}
	return m.startTicks()
}

// listenPages waits for the next browser frames, if browsing is wired.
func (m *Model) listenPages() tea.Cmd {
	if m.opts.Pages == nil {
		return nil
	}
	return m.opts.Pages.listen(m.opts.context(), m.opts.UI.Page.ShotWidth)
}

func (m *Model) tick() tea.Cmd {
	if !m.opts.UI.Animations {
		return nil
	}
	gen := m.blink
	return tea.Tick(m.opts.UI.CaretPeriod.Std()/2, func(time.Time) tea.Msg { return caretTick{gen: gen} })
}

// resetCaret shows the caret solid while the user types and restarts the
// blink cycle.
func (m *Model) resetCaret() tea.Cmd {
	m.caretOn = true
	m.blink++
	return m.tick()
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.handle(msg)
	if world := m.syncWorld(); world != nil {
		cmd = tea.Batch(cmd, world)
	}
	m.layoutDock()
	m.layoutPage()
	m.layoutWorld()
	if hero := m.layoutHero(); hero != nil {
		cmd = tea.Batch(cmd, hero)
	}
	return model, cmd
}

func (m *Model) handle(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, chunk := msg.(chunkMsg); !chunk {
		// Every other message sees the turn as streamed so far; for an
		// animation tick this is the frame's batch of chunks.
		m.flushChunks()
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fitPanel()
	case wakeMsg:
		return m, m.onWake(msg)
	case caretTick:
		if msg.gen == m.blink {
			m.caretOn = !m.caretOn
			return m, m.tick()
		}
	case InfoMsg:
		m.info = Info(msg)
	case UpdateMsg:
		m.update = msg
	case SetupMsg:
		m.setup = &msg
		if msg.Stage == domain.SetupDone && !msg.Failed {
			m.setup = nil
		}
	case BrowserSetupMsg:
		m.browser = &msg
		if msg.Stage == domain.BrowserDone && !msg.Failed {
			m.browser = nil
		}
	case AppendMsg:
		m.transcript.Append(msg.Entry)
	case RefreshMsg:
	case chunkMsg:
		return m, m.onChunk(msg)
	case askMsg:
		return m, m.onAsk(msg)
	case offerDone:
		return m, m.onOfferDone(msg)
	case animTick:
		return m, m.onAnim(msg)
	case loopMsg:
		return m, m.onLoop(msg)
	case dockTick:
		return m, m.onDockTick(msg)
	case dockWake:
		return m, m.onDockWake(msg)
	case worldWake:
		return m, m.onWorldWake(msg)
	case reportMsg:
		return m, m.onReport()
	case pageMsg:
		m.page.add(msg.frames, m.opts.UI.Page.History)
		return m, m.listenPages()
	case editedMsg:
		return m, m.onEdited(msg)
	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())
	case taskMsg:
		return m, m.apply(msg.out)
	case tea.PasteMsg:
		if m.panel != nil {
			// A paste belongs to the open view, like typed text: /login
			// takes its key this way, so it never reaches the prompt.
			m.panel.Type(msg.Content)
			return m, m.preview()
		}
		m.editor.Insert(msg.Content)
		m.syncPalette()
		return m, m.resetCaret()
	case tea.MouseWheelMsg:
		return m, m.wheel(msg.Mouse())
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// wheel moves the open view or the palette under the pointer, if it
// scrolls, and the transcript otherwise.
func (m *Model) wheel(ev tea.Mouse) tea.Cmd {
	step := m.opts.UI.ScrollStep
	switch ev.Button {
	case tea.MouseWheelUp:
		step = -step
	case tea.MouseWheelDown:
	default:
		return nil
	}
	switch {
	case m.panel != nil && m.wheelView(ev.Y, step):
		return m.preview()
	case m.panel == nil && m.wheelPalette(ev.Y, step):
		return nil
	}
	m.scroll(-step)
	return nil
}

func (m *Model) scroll(delta int) {
	m.transcript.Scroll(m.opts.Kit, m.bodyWidth(), m.transcriptHeight(), delta)
}

// key runs the action bound to a key, or types its text.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	act, bound := m.opts.Keys.Resolve(msg.String())
	if m.turn != nil && m.turn.asking != nil {
		if cmd, used := m.askKey(msg, act, bound); used {
			return cmd
		}
	}
	if bound && act == ActToggleOutput && m.closePager() {
		return nil
	}
	if m.panel != nil {
		if cmd, used := m.viewKey(msg, act, bound); used {
			return cmd
		}
	}
	if m.dock.focused {
		if cmd, used := m.dockKey(act, bound); used {
			return cmd
		}
	}
	if bound {
		if cmd, used := m.paletteKey(act); used {
			return cmd
		}
	}
	if !bound {
		if msg.Text == "" {
			return nil
		}
		m.editor.Insert(msg.Text)
		m.syncPalette()
		return m.resetCaret()
	}
	switch act {
	case ActQuit:
		return tea.Quit
	case ActInterrupt:
		m.interrupt()
		return nil
	case ActSubmit:
		return m.submit()
	case ActSendNow:
		return m.send(true)
	case ActUnqueue:
		m.unqueue()
		return nil
	case ActClearQueue:
		m.queue.items, m.queue.jump = nil, false
		return nil
	case ActRetry:
		if m.turn == nil && m.failed != nil {
			return m.stream(m.failed)
		}
		return nil
	case ActToggleThinking:
		m.toggleThinking()
		return nil
	case ActTogglePage:
		m.page.toggle()
		return nil
	case ActToggleOutput:
		return m.toggleOutput()
	case ActAgents:
		return m.openCommand(commands.AgentsName)
	case ActStatus:
		return m.openCommand(commands.StatusName)
	case ActBackground:
		return m.background()
	case ActPermissions:
		return m.openCommand(commands.PermissionsName)
	case ActWorld:
		return m.toggleWorld()
	case ActDockKill:
		return nil
	case ActPagePrev:
		m.page.step(-1)
		return nil
	case ActPageNext:
		m.page.step(1)
		return nil
	case ActScrollUp, ActScrollDown, ActPageUp, ActPageDown, ActTop, ActBottom:
		m.view(act)
		return nil
	case ActComplete:
		m.completeArg()
		return nil
	default:
		m.edit(act)
		m.syncPalette()
		return m.resetCaret()
	}
}

// view handles actions that move the transcript.
func (m *Model) view(act Action) {
	page := max(1, m.transcriptHeight()-1)
	switch act {
	case ActScrollUp:
		m.scroll(m.opts.UI.ScrollStep)
	case ActScrollDown:
		m.scroll(-m.opts.UI.ScrollStep)
	case ActPageUp:
		m.scroll(page)
	case ActPageDown:
		m.scroll(-page)
	case ActTop:
		m.transcript.Top(m.opts.Kit, m.bodyWidth(), m.transcriptHeight())
	case ActBottom:
		m.transcript.Bottom()
	default:
	}
}

// edit handles actions on the prompt buffer.
func (m *Model) edit(act Action) {
	e := &m.editor
	switch act {
	case ActNewline:
		e.Insert("\n")
	case ActUp:
		// On an empty prompt, up takes back the last queued message
		// before it walks the history.
		if !m.editQueued() && !e.Up() {
			m.recallHistory(-1)
		}
	case ActDown:
		// Past the prompt's last line, down walks back through the
		// history to the draft, then moves into the thread list.
		if !e.Down() && (m.recall < len(m.history) || !m.focusDock()) {
			m.recallHistory(1)
		}
	case ActLeft:
		e.Left()
	case ActRight:
		e.Right()
	case ActWordLeft:
		e.WordLeft()
	case ActWordRight:
		e.WordRight()
	case ActHome:
		e.Home()
	case ActEnd:
		e.End()
	case ActBackspace:
		e.Backspace()
	case ActDelete:
		e.Delete()
	case ActDeleteWord:
		e.DeleteWord()
	case ActClear:
		e.Reset()
	default:
	}
}

// recallHistory steps through submitted prompts, keeping the unsent
// draft at the end of the list.
func (m *Model) recallHistory(dir int) {
	next := m.recall + dir
	if next < 0 || next > len(m.history) {
		return
	}
	if m.recall == len(m.history) {
		m.draft = m.editor.Value()
	}
	m.recall = next
	if next == len(m.history) {
		m.editor.SetValue(m.draft)
		return
	}
	m.editor.SetValue(m.history[next])
}

// toggleThinking flips thinking for every block, dropping per-block
// choices.
func (m *Model) toggleThinking() {
	m.showThinking = !m.showThinking
	m.transcript.Each(func(e Entry) {
		if live, ok := e.(*LiveEntry); ok {
			live.resetOpen()
		}
	})
}

// clickable entries react to a click on one of their lines.
type clickable interface{ Click(line int) bool }

// transcriptTop is the screen row where the transcript starts, below the
// header and its rule.
const transcriptTop = 2

func (m *Model) click(ev tea.Mouse) tea.Cmd {
	if m.panel != nil {
		if cmd, used := m.clickView(ev.Y); used {
			return cmd
		}
	} else if cmd, ran := m.clickPalette(ev.Y); ran {
		return cmd
	}
	e, line, ok := m.transcript.Hit(m.opts.Kit, m.bodyWidth(), m.transcriptHeight(), ev.Y-transcriptTop)
	if !ok {
		return nil
	}
	if cmd, answered := m.clickAsk(e, line); answered {
		return cmd
	}
	if live, ok := e.(*LiveEntry); ok {
		// A click on a tool call opens or folds its output.
		if b := live.cardAt(line); b != nil && live.expandable(b) {
			return m.toggleCard(live, b)
		}
	}
	if c, ok := e.(clickable); ok {
		c.Click(line)
	}
	return nil
}

// submit sends the prompt, or queues it while a turn runs.
func (m *Model) submit() tea.Cmd { return m.send(false) }

func (m *Model) editorView() editorView {
	k := m.opts.Kit
	g := k.Glyphs()
	prefix := k.Paint(kit.TonePrimary, g.Cursor) + " "
	return editorView{
		prefix: prefix, cont: spaces(kit.Width(prefix)),
		placeholder: m.placeholder(), caretOn: m.caretOn, maxRows: m.opts.UI.PromptMaxRows,
	}
}

func (m *Model) promptLines() []string {
	return m.editor.Render(m.opts.Kit, m.width, m.editorView())
}

// footerLines are the open view or the palette, the loop and banner
// lines, the queue, and the prompt.
func (m *Model) footerLines() []string {
	above := m.viewLines()
	if above == nil {
		above = m.paletteLines()
	}
	for _, line := range []string{m.loopLine(), m.noKeyLine()} {
		if line != "" {
			above = append(above, line)
		}
	}
	above = append(above, m.queueLines()...)
	return append(above, m.promptLines()...)
}

func (m *Model) transcriptHeight() int {
	return max(0, m.height-chromeRows-len(m.footerLines())-m.belowRows()-m.gap()-m.worldRows())
}

// belowRows are the rows under the prompt but the status bar: the
// prompt's bottom rule, the mode line, the thread list and the gap
// above the status bar.
func (m *Model) belowRows() int { return len(m.modeLines()) + len(m.dockLines()) + m.gap() }

// gap is the blank rows between the screen's blocks: the transcript and
// the prompt, the prompt and the mode line, the mode line and the
// thread list, the list and the status bar (ui.layout.section_gap). On
// a terminal too short to keep ui.layout.min_transcript_rows of
// transcript with them, the gaps collapse before any content is cut.
func (m *Model) gap() int {
	lay := m.opts.UI.Layout
	if lay.SectionGap <= 0 {
		return 0
	}
	// What the screen holds without gaps, and how many gaps it has.
	rows := chromeRows + len(m.footerLines()) + 1 + lay.MinTranscriptRows + m.worldRows()
	gaps := 2
	if m.modeLine() != "" {
		rows++
		gaps++
	}
	if m.opts.Dock != nil {
		rows += min(m.rowCount(), m.opts.UI.Dock.MaxRows)
		gaps++
	}
	if m.height-rows < gaps*lay.SectionGap {
		return 0
	}
	return lay.SectionGap
}

// blanks are n blank lines.
func blanks(n int) []string { return make([]string, n) }

// paneWidth is the live page view's width beside the transcript: none
// until a page shows, or when the terminal is too narrow.
func (m *Model) paneWidth() int {
	cfg := m.opts.UI.Page
	if !m.page.visible() || m.width < cfg.MinWidth {
		return 0
	}
	return int(float64(m.width) * cfg.Ratio)
}

// bodyWidth is the transcript's width: the whole terminal, less the page
// view and its separator column.
func (m *Model) bodyWidth() int {
	if w := m.paneWidth(); w > 0 {
		return m.width - w - 1
	}
	return m.width
}

// layoutPage renders the page view for the current size. It runs after
// every update, so View only reads its lines.
func (m *Model) layoutPage() {
	if w := m.paneWidth(); w > 0 {
		m.page.render(m.opts.Kit, &m.opts.Text, m.opts.UI.Page, w, m.transcriptHeight())
	}
}

// View renders the whole screen: exactly height lines of width cells.
func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	if m.opts.UI.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.WindowTitle = m.opts.Text.Name
	return v
}

func (m *Model) render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	k := m.opts.Kit
	prompt := m.footerLines()
	body, below := m.transcript.View(k, m.bodyWidth(), m.transcriptHeight())
	if bw := m.bodyWidth(); bw < m.width {
		body = besides(body, m.page.lines, bw, k.Paint(kit.ToneDim, k.Glyphs().Box.Vertical))
	}
	rule := k.Rule(m.width)
	if below > 0 {
		note := " " + fmt.Sprintf(m.opts.Text.ScrollMore, below) + " "
		rule = k.Spread("", k.Paint(kit.ToneMuted, note), "", m.width)
	}
	lines := make([]string, 0, m.height)
	lines = append(lines, m.header(), k.Rule(m.width))
	gap := blanks(m.gap())
	lines = append(lines, body...)
	lines = append(lines, m.world.lines...)
	lines = append(lines, gap...)
	lines = append(lines, rule)
	lines = append(lines, prompt...)
	lines = append(lines, m.modeLines()...)
	lines = append(lines, m.dockLines()...)
	lines = append(lines, gap...)
	lines = append(lines, m.status())
	if len(lines) > m.height {
		lines = lines[len(lines)-m.height:]
	}
	for i, l := range lines {
		// Last line of defence: nothing may wrap the terminal. A line
		// is never wider in cells than in bytes, so a short one is
		// skipped without measuring it.
		if len(l) > m.width {
			lines[i] = ansi.Truncate(l, m.width, "")
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) header() string {
	k := m.opts.Kit
	session := m.info.Session
	if session == "" {
		session = m.opts.Text.Untitled
	}
	model := m.info.Model
	if model == "" {
		model = m.opts.Text.NoModel
	}
	// The site's header mark, its block caret blinking with the prompt's.
	left := k.Wordmark(m.opts.Text.Name, m.caretOn)
	right := k.Paint(kit.ToneStrong, model)
	if m.info.Backend == BackendMock {
		// Scripted answers must never pass for real ones.
		right = k.Paint(kit.ToneDanger, m.opts.Text.HeaderMock) + " " + right
	}
	center := session
	if m.info.Goal != "" {
		center = fmt.Sprintf(m.opts.Text.HeaderGoal, m.info.Goal)
	}
	// The center takes what room the bar has; it is cut, not dropped,
	// so it never runs into the sides (the MOCK marker widens the
	// right one). It is centered, so the wider side bounds it on both.
	room := m.width - 2*max(kit.Width(left), kit.Width(right)) - headerGap
	return fitBar(left, k.Truncate(k.Paint(kit.ToneMuted, center), max(0, room)), right, m.width, k.Spread)
}

// noKeyLine is the banner above the prompt while no API key is set and
// so nothing runs.
func (m *Model) noKeyLine() string {
	if !m.info.NoKey {
		return ""
	}
	return m.banner(fmt.Sprintf(m.opts.Text.NoKey, m.opts.KeyEnv))
}

// banner is a warning line above the prompt.
func (m *Model) banner(text string) string {
	k := m.opts.Kit
	return k.Truncate(k.Paint(kit.ToneDanger, k.Glyphs().Section+" "+text), m.width)
}

// fitBar lays out a three-part bar, dropping the middle part when the
// terminal is too narrow for all three.
func fitBar(left, center, right string, width int, layout func(l, c, r string, w int) string) string {
	if line := layout(left, center, right, width); kit.Width(line) <= width {
		return line
	}
	return layout(left, "", right, width)
}
