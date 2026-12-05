package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/markdown"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// turnState is where a live answer stands.
type turnState uint8

const (
	stateStreaming turnState = iota
	stateReconnecting
	stateDone
	stateFailed
	stateInterrupted
	// stateBackground: the turn ended, its swarm runs on.
	stateBackground
)

// toolStatus is a tool card's state.
type toolStatus uint8

const (
	toolRunning toolStatus = iota
	toolDone
	toolFailed
)

type toolCard struct {
	call   domain.ToolCall
	status toolStatus
	// label names the swarm run a swarm or agent call started; the
	// card shows it instead of the arguments.
	label string
	// args is the call's compact argument preview, made once.
	args string
	// out is the call's output, streamed and then its result's.
	out callOutput
}

// cardLine is the rendered line a tool card starts on, from the latest
// render, so a click can find it.
type cardLine struct {
	line  int
	block *block
}

// blockKind orders what a turn shows.
type blockKind uint8

const (
	blockThinking blockKind = iota
	blockText
	blockTool
	// blockNote is a quiet line about the turn, such as a compaction.
	blockNote
	blockAsk
	// blockConsent asks whether the prompt runs as a swarm.
	blockConsent
	// blockSwarm is a running swarm's progress, replaced as it moves.
	blockSwarm
	// blockOffer offers a finished run's branch.
	blockOffer
)

// group is the run of blocks a kind belongs to: a turn spaces its
// groups apart, while the lines of one group stay together, so a run of
// tool calls and the questions and notes between them reads as one.
func (k blockKind) group() blockKind {
	switch k {
	case blockTool, blockNote, blockAsk:
		return blockTool
	case blockThinking, blockText, blockConsent, blockSwarm, blockOffer:
		return k
	}
	return k
}

// block is one piece of a turn, in arrival order: a run of thinking, a
// run of answer text, or a tool card.
type block struct {
	kind blockKind
	text strings.Builder
	card toolCard
	// md renders a text block's markdown as it streams.
	md      *markdown.Doc
	ask     *askCard
	consent *consentCard
	offer   *offerCard
	swarm   domain.SwarmProgress
	// call is the tool call a swarm block's run belongs to.
	call domain.ToolCallID
	// rev counts changes to a thinking, text or tool block's content;
	// cache keeps their lines, and wrapped a thinking block's settled
	// rows.
	rev     uint64
	cache   blockLines
	wrapped lineWrap
}

// LiveEntry is an assistant turn as it streams: thinking, answer text
// and tool cards in the order they arrive, then a quiet status line for
// reconnects and failures. It changes only in Update; every change bumps
// its version so the transcript re-renders just this entry.
type LiveEntry struct {
	text  *Text
	shown *bool // the shell's global thinking toggle

	blocks    []*block
	state     turnState
	reconnect domain.Reconnecting
	failure   string
	// open overrides the global thinking toggle for this turn.
	open *bool
	// lastDelta is when text last arrived; the newest line stays dim
	// until the rise duration has passed, the terminal's "rise" motion.
	lastDelta time.Time
	rising    bool
	version   uint64
	// work is the working line shown while the turn runs (working.go).
	work workLine
	// headers are the rendered line numbers of thinking headers, from the
	// latest render, so a click can find them.
	headers []int
	// swarmRows caps the steps listed per swarm layer (ui.swarm_rows).
	swarmRows int
	// blockGap is the blank rows between the turn's groups of blocks
	// (ui.layout.block_gap).
	blockGap int
	// backgroundKey sends a running swarm to the background; the
	// progress shows it as a hint.
	backgroundKey string
	// render renders answer text as markdown.
	render *markdown.Renderer
	// outputs say which tools show their output under the card, and
	// how; ui bounds it, and outputKey opens and folds it.
	outputs   Outputs
	ui        config.UI
	outputKey string
	// cards are the tool cards' first lines, from the latest render.
	cards []cardLine
}

func newLiveEntry(text *Text, shown *bool) *LiveEntry {
	return &LiveEntry{text: text, shown: shown}
}

func (e *LiveEntry) touch() { e.version++ }

// Version implements Entry.
func (e *LiveEntry) Version() uint64 { return e.version }

// run returns the open block of kind, starting a new one when the last
// block is of another kind.
func (e *LiveEntry) run(kind blockKind) *block {
	if n := len(e.blocks); n > 0 && e.blocks[n-1].kind == kind {
		return e.blocks[n-1]
	}
	b := &block{kind: kind}
	e.blocks = append(e.blocks, b)
	return b
}

// swarmBlock returns the progress block of the run call started,
// adding it.
func (e *LiveEntry) swarmBlock(call domain.ToolCallID) *block {
	for _, b := range e.blocks {
		if b.kind == blockSwarm && b.call == call {
			return b
		}
	}
	b := &block{kind: blockSwarm, call: call}
	e.blocks = append(e.blocks, b)
	return b
}

// toolBlock returns the card of call, or nil.
func (e *LiveEntry) toolBlock(call domain.ToolCallID) *block {
	for _, b := range e.blocks {
		if b.kind == blockTool && b.card.call.ID == call {
			return b
		}
	}
	return nil
}

// following reports whether the turn still follows call's run: its card
// is running, or the progress came with no card.
func (e *LiveEntry) following(call domain.ToolCallID) bool {
	b := e.toolBlock(call)
	return b == nil || b.card.status == toolRunning
}

// answer is the visible answer text so far.
func (e *LiveEntry) answer() string {
	var b strings.Builder
	for _, bl := range e.blocks {
		if bl.kind == blockText {
			b.WriteString(bl.md.Text())
		}
	}
	return b.String()
}

// apply folds one chunk in.
func (e *LiveEntry) apply(c domain.Chunk, now time.Time) {
	if e.state == stateReconnecting {
		if _, again := c.(domain.Reconnecting); !again {
			e.state = stateStreaming
		}
	}
	e.work.count(c, now)
	switch c := c.(type) {
	case domain.TextDelta:
		b := e.run(blockText)
		if b.md == nil {
			b.md = e.render.Doc()
		}
		b.md.Append(c.Text)
		b.rev++
		e.lastDelta, e.rising = now, true
	case domain.ThinkingDelta:
		b := e.run(blockThinking)
		b.text.WriteString(c.Text)
		b.rev++
	case domain.ToolCallChunk:
		e.blocks = append(e.blocks, &block{kind: blockTool, card: toolCard{call: c.Call, args: compactArgs(c.Call.Args)}})
	case domain.ToolOutputChunk:
		if b := e.toolBlock(c.Call); b != nil && b.card.status == toolRunning {
			b.card.out.add(c.Text, c.Stderr, int(e.ui.Output.MaxBytes))
		}
	case domain.ToolResultChunk:
		for _, b := range e.blocks {
			if b.kind == blockTool && b.card.call.ID == c.Result.CallID {
				b.card.status = toolDone
				if c.Result.IsError {
					b.card.status = toolFailed
				}
				b.card.out.settle(c.Result)
				b.rev++
			}
		}
	case domain.Reconnecting:
		e.state, e.reconnect = stateReconnecting, c
	case domain.Compacted:
		format := e.text.Compacted
		if c.Auto {
			format = e.text.AutoCompacted
		}
		b := &block{kind: blockNote}
		fmt.Fprintf(&b.text, format, kit.Count(c.Before), kit.Count(c.After))
		e.blocks = append(e.blocks, b)
	case domain.SwarmProgress:
		if b := e.toolBlock(c.Call); b != nil && c.Label != "" {
			b.card.label = c.Label
			b.rev++
		}
		if len(c.Layers) > 0 {
			e.swarmBlock(c.Call).swarm = c
		}
	case domain.RunReported:
		// The summary's first line: where the work is follows in the
		// report the agent reads.
		summary, _, _ := strings.Cut(c.Summary, "\n")
		b := &block{kind: blockNote}
		fmt.Fprintf(&b.text, e.text.RunReported, c.Label, c.Status, summary)
		e.blocks = append(e.blocks, b)
	case domain.UsageChunk, domain.DoneChunk, domain.Resumed:
	}
	e.touch()
}

// finish ends the turn; tools still running then count as failed.
func (e *LiveEntry) finish(state turnState, failure string) {
	e.state, e.failure, e.rising = state, failure, false
	e.work.settle()
	for _, b := range e.blocks {
		if b.kind == blockTool && b.card.status == toolRunning && state != stateDone {
			b.card.status = toolFailed
			b.rev++
		}
		if b.kind == blockAsk && b.ask.open() {
			b.ask.unanswered = true
		}
		if b.kind == blockConsent && b.consent.open() {
			b.consent.unanswered = true
		}
		if b.kind == blockOffer && b.offer.open() {
			b.offer.unanswered = true
		}
		if b.kind == blockText {
			b.md.Finish()
			b.rev++
		}
	}
	e.touch()
}

// animating reports whether the entry needs ticks.
func (e *LiveEntry) animating() bool {
	return e.state == stateStreaming || e.state == stateReconnecting || e.rising
}

// tick advances the spinner and settles risen text. The entry is
// redrawn only when one of them moved.
func (e *LiveEntry) tick(now time.Time, rise time.Duration) {
	moved := false
	if e.rising && now.Sub(e.lastDelta) >= rise {
		e.rising, moved = false, true
	}
	if (e.working() || e.runningTools()) && e.work.advance(now, e.retryLeft()) {
		moved = true
	}
	if moved {
		e.touch()
	}
}

func (e *LiveEntry) runningTools() bool {
	for _, b := range e.blocks {
		if b.kind == blockTool && b.card.status == toolRunning {
			return true
		}
	}
	return false
}

func (e *LiveEntry) thinkingOpen() bool {
	if e.open != nil {
		return *e.open
	}
	return *e.shown
}

// Click toggles this turn's thinking when a thinking header is clicked.
// It reports whether anything changed.
func (e *LiveEntry) Click(line int) bool {
	if !slices.Contains(e.headers, line) {
		return false
	}
	open := !e.thinkingOpen()
	e.open = &open
	e.touch()
	return true
}

// resetOpen drops the per-turn override, after a global toggle.
func (e *LiveEntry) resetOpen() {
	e.open = nil
	e.touch()
}

// Lines implements Entry.
func (e *LiveEntry) Lines(k *kit.Kit, width int) []string {
	var out []string
	e.headers = e.headers[:0]
	e.cards = e.cards[:0]
	lastText := -1
	for i, b := range e.blocks {
		if b.kind == blockText {
			lastText = i
		}
	}
	for i, b := range e.blocks {
		if i > 0 && b.kind.group() != e.blocks[i-1].kind.group() {
			out = append(out, blanks(e.blockGap)...)
		}
		switch b.kind {
		case blockThinking:
			e.headers = append(e.headers, len(out))
			open := e.thinkingOpen()
			out = append(out, b.cache.get(k, width, blockKey{rev: b.rev, open: open}, func() []string { return e.thinkingLines(k, b, width, open) })...)
		case blockText:
			lines := b.cache.get(k, width, blockKey{rev: b.rev}, func() []string { return b.md.Lines(k, width) })
			out = append(out, lines...)
			if e.rising && i == lastText && len(lines) > 0 {
				// The newest row rises: drawn dim until it settles. The
				// cached lines stay as they are.
				out[len(out)-1] = k.Paint(kit.ToneDim, ansi.Strip(lines[len(lines)-1]))
			}
		case blockTool:
			// A running card's spinner moves with the working line's
			// glyph; otherwise a card changes only with its status or
			// label (rev).
			key := blockKey{rev: b.rev}
			if b.card.status == toolRunning {
				key.frame = e.work.glyphStep()
			}
			e.cards = append(e.cards, cardLine{line: len(out), block: b})
			out = append(out, b.cache.get(k, width, key, func() []string { return []string{e.card(k, &b.card, width)} })...)
			// The output has its own cache: a spinner frame does not
			// re-render it.
			out = append(out, e.outputLines(k, b, width)...)
		case blockAsk:
			out = append(out, e.askLines(k, b.ask, width, len(out))...)
		case blockConsent:
			out = append(out, e.consentLines(k, b.consent, width, len(out))...)
		case blockOffer:
			out = append(out, e.offerLines(k, b.offer, width, len(out))...)
		case blockSwarm:
			out = append(out, e.swarmLines(k, b.swarm, width, e.swarmRows)...)
			if e.state == stateStreaming && e.backgroundKey != "" && e.following(b.call) {
				hint := fmt.Sprintf(e.text.SwarmBackground, e.backgroundKey)
				out = append(out, k.Truncate("  "+k.Paint(kit.ToneDim, hint), width))
			}
		case blockNote:
			out = append(out, k.Truncate(k.Paint(kit.TonePrimary, k.Glyphs().Section)+" "+k.Paint(kit.ToneMuted, b.text.String()), width))
		}
	}
	if e.working() {
		// The working line stands apart from the turn's last block.
		if len(out) > 0 {
			out = append(out, blanks(e.blockGap)...)
		}
		out = append(out, e.workingLine(k, width))
	} else if status := e.statusLine(k); status != "" {
		out = append(out, status)
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}

// thinkingLines renders a thinking block, folded or open. Open, it
// re-wraps only the rows that are still arriving.
func (e *LiveEntry) thinkingLines(k *kit.Kit, b *block, width int, open bool) []string {
	g := k.Glyphs()
	think := b.text.String()
	if !open {
		label := fmt.Sprintf(e.text.ThinkingFolded, len(strings.Fields(think)))
		return []string{k.Paint(kit.ToneMuted, g.Tree.Closed+label)}
	}
	gutter := k.Paint(kit.ToneDim, g.Box.Vertical) + " "
	body := b.wrapped.wrap(k, think, width, kit.ToneThinking, gutter)
	return append([]string{k.Paint(kit.ToneMuted, g.Tree.Open+e.text.Thinking)}, body...)
}

// spinner is the working line's glyph, which running tool cards and
// swarm marks show too, so everything that spins keeps one calm beat.
func (e *LiveEntry) spinner(k *kit.Kit) string {
	s := k.Glyphs().Working.Spinner
	if len(s) == 0 {
		return ""
	}
	return s[e.work.glyph(len(s))]
}

// statusLine is the quiet line under an ended turn.
func (e *LiveEntry) statusLine(k *kit.Kit) string {
	switch e.state {
	case stateStreaming, stateReconnecting:
	case stateFailed:
		return k.Paint(kit.ToneMuted, e.failure)
	case stateInterrupted:
		return k.Paint(kit.ToneDim, k.Glyphs().Section+" "+e.text.Interrupted)
	case stateBackground:
		return k.Paint(kit.ToneMuted, k.Glyphs().Section+" "+e.text.Backgrounded)
	case stateDone:
	}
	return ""
}

// swarming reports whether the turn is running a swarm it can send to
// the background.
func (e *LiveEntry) swarming() bool {
	return e.state == stateStreaming && slices.ContainsFunc(e.blocks, func(b *block) bool {
		return b.kind == blockSwarm && e.following(b.call)
	})
}

// argPreviewRunes bounds the argument preview on a tool card.
const argPreviewRunes = 80

// card renders one tool call: status mark, name, compact arguments.
func (e *LiveEntry) card(k *kit.Kit, t *toolCard, width int) string {
	g := k.Glyphs()
	var mark string
	switch t.status {
	case toolRunning:
		mark = k.Paint(kit.TonePrimary, e.spinner(k))
	case toolDone:
		mark = k.Paint(kit.ToneSuccess, g.Check)
	case toolFailed:
		mark = k.Paint(kit.ToneDanger, g.Cross)
	}
	line := mark + " " + k.Paint(kit.ToneStrong, string(t.call.Name))
	if t.label != "" {
		line += " " + k.Paint(kit.ToneText, t.label)
	} else if spec, ok := e.text.ToolLines[string(t.call.Name)]; ok {
		line += toolMessage(k, spec, e.text.ToolTag, t.call.Args)
	} else if t.args != "" {
		line += " " + k.Paint(kit.ToneMuted, t.args)
	}
	if t.status == toolRunning {
		line += " " + k.Paint(kit.ToneDim, e.text.ToolRunning)
	}
	return k.Truncate(line, width)
}

// toolMessage renders a message tool's arguments: the message, then
// its tag dim and set off by tagFormat, so a state never reads as part
// of the sentence.
func toolMessage(k *kit.Kit, spec ToolLine, tagFormat string, raw json.RawMessage) string {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	out := ""
	if msg := oneLine(args[spec.Message]); msg != "" {
		out += " " + k.Paint(kit.ToneMuted, domain.TruncateRunes(msg, argPreviewRunes))
	}
	tags := make([]string, 0, len(spec.Tag))
	for _, name := range spec.Tag {
		if v := oneLine(args[name]); v != "" {
			tags = append(tags, v)
		}
	}
	if len(tags) > 0 {
		out += " " + k.Paint(kit.ToneDim, fmt.Sprintf(tagFormat, strings.Join(tags, k.Glyphs().Of)))
	}
	return out
}

// oneLine is an argument's value on one line; empty when it is unset.
func oneLine(v any) string {
	if v == nil {
		return ""
	}
	return strings.Join(strings.Fields(fmt.Sprint(v)), " ")
}

// compactArgs shows tool arguments on one line: the values of a flat
// object, or the raw JSON.
func compactArgs(raw json.RawMessage) string {
	return domain.ToolCall{Args: raw}.Preview(argPreviewRunes)
}
