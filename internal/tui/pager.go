package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/output"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// outputPager shows output too long for the transcript in a view above
// the prompt that scrolls: the call's line, its output wrapped to the
// width, and where the view is. esc or the output key closes it.
type outputPager struct {
	title string
	lines []output.Line
	// cut counts the lines beyond ui.output.max_lines, not kept.
	cut  int
	text *Text
	key  string
	// height is the rows the shell gives the view; top is the first
	// output row shown.
	height, top int
	// atEnd shows the end until the first scroll.
	atEnd bool
	// rows are the wrapped output rows, rendered once per kit and width.
	rows  blockLines
	count int
}

var (
	_ commands.View     = (*outputPager)(nil)
	_ commands.Sizer    = (*outputPager)(nil)
	_ commands.Pager    = (*outputPager)(nil)
	_ commands.Scroller = (*outputPager)(nil)
)

// pagerChrome is the title and hint rows around the output.
const pagerChrome = 2

// pager opens a card's whole output; a command's opens at its end.
func (e *LiveEntry) pager(b *block, k *kit.Kit) *outputPager {
	v := b.card.out.text()
	spec, _ := e.outputSpec(b.card)
	opts := outputOptions(k, e.ui)
	lines := output.Head(v.text, v.stderr, e.ui.Output.MaxLines, opts)
	for _, l := range output.Head(v.note, nil, e.ui.Output.MaxLines, opts) {
		lines = append(lines, output.Line{Text: l.Text, Err: v.failed, Note: !v.failed})
	}
	title := string(b.card.call.Name)
	if b.card.args != "" {
		title += " " + b.card.args
	}
	p := &outputPager{title: title, lines: lines, cut: v.lines() - len(lines), text: e.text, key: e.outputKey}
	p.atEnd = spec.From == OutputTail
	return p
}

// render wraps the output rows; the count is kept for scrolling.
func (p *outputPager) render(k *kit.Kit, width int) []string {
	rows := p.rows.get(k, width, blockKey{}, func() []string {
		lead, indent := output.Gutter(k)
		shape := output.Shape{Lead: lead, Indent: indent, Wrap: true}
		if p.cut > 0 {
			shape.More = fmt.Sprintf(p.text.OutputPagerCut, p.cut)
		}
		return output.Render(k, p.lines, width, shape)
	})
	p.count = len(rows)
	return rows
}

// body is how many output rows show.
func (p *outputPager) body() int { return max(1, p.height-pagerChrome) }

// clamp keeps the first row in range, once the rows are known.
func (p *outputPager) clamp() {
	if p.count == 0 {
		return
	}
	if p.atEnd {
		p.top, p.atEnd = p.count, false
	}
	p.top = max(0, min(p.top, p.count-p.body()))
}

// Lines implements commands.View.
func (p *outputPager) Lines(k *kit.Kit, width int) []string {
	rows := p.render(k, width)
	top := p.top
	if p.atEnd {
		top = len(rows)
	}
	top = max(0, min(top, len(rows)-p.body()))
	end := min(len(rows), top+p.body())
	pos := k.Paint(kit.ToneDim, fmt.Sprintf(p.text.OutputPagerPosition, min(top+1, end), end, len(rows)))
	head := k.Spread(k.Truncate(k.Paint(kit.ToneStrong, p.title), max(0, width-kit.Width(pos)-1)), "", pos, width)
	out := make([]string, 0, end-top+pagerChrome)
	out = append(out, head)
	out = append(out, rows[top:end]...)
	return append(out, k.Truncate(k.Paint(kit.ToneDim, fmt.Sprintf(p.text.OutputPagerHint, p.key)), width))
}

// Nav implements commands.View: up and down scroll a row, esc closes.
func (p *outputPager) Nav(_ context.Context, n commands.Nav) (commands.Outcome, bool) {
	switch n {
	case commands.NavUp:
		p.scroll(-1)
	case commands.NavDown:
		p.scroll(1)
	case commands.NavCancel:
		return nil, true
	case commands.NavSelect, commands.NavErase:
	}
	return nil, false
}

// Type implements commands.View; the pager takes no text.
func (p *outputPager) Type(string) {}

// Resize implements commands.Sizer.
func (p *outputPager) Resize(_, height int) {
	p.height = height
	p.clamp()
}

// Page implements commands.Pager.
func (p *outputPager) Page(pg commands.Page) {
	switch pg {
	case commands.PageUp:
		p.scroll(-p.body())
	case commands.PageDown:
		p.scroll(p.body())
	case commands.PageTop:
		p.top, p.atEnd = 0, false
	case commands.PageBottom:
		p.atEnd = true
		p.clamp()
	}
}

// Scroll implements commands.Scroller.
func (p *outputPager) Scroll(lines int) bool {
	p.scroll(lines)
	return true
}

func (p *outputPager) scroll(n int) {
	p.clamp()
	p.top += n
	p.clamp()
}

// latestOutput is the newest tool card whose output the output key
// changes, and its turn.
func (m *Model) latestOutput() (*LiveEntry, *block) {
	var entry *LiveEntry
	var card *block
	m.transcript.Each(func(e Entry) {
		live, ok := e.(*LiveEntry)
		if !ok {
			return
		}
		for _, b := range live.blocks {
			if b.kind == blockTool && live.expandable(b) {
				entry, card = live, b
			}
		}
	})
	return entry, card
}

// callCard is the tool card of call in the transcript, if it shows.
func (m *Model) callCard(call domain.ToolCallID) (*LiveEntry, *block) {
	var entry *LiveEntry
	var card *block
	if call == "" {
		return nil, nil
	}
	m.transcript.Each(func(e Entry) {
		if live, ok := e.(*LiveEntry); ok {
			if b := live.toolBlock(call); b != nil {
				entry, card = live, b
			}
		}
	})
	return entry, card
}

// toggleOutput opens or folds the latest call's output.
func (m *Model) toggleOutput() tea.Cmd {
	e, b := m.latestOutput()
	if b == nil {
		return nil
	}
	return m.toggleCard(e, b)
}

// toggleCard opens or folds a card's output inline, or opens it in the
// pager when it is too long for the transcript.
func (m *Model) toggleCard(e *LiveEntry, b *block) tea.Cmd {
	if _, ok := e.outputSpec(b.card); !ok || e.toggleOutput(b) {
		return nil
	}
	return m.apply(commands.Open{View: e.pager(b, m.opts.Kit)})
}

// closePager closes the output pager, if it is open.
func (m *Model) closePager() bool {
	if _, ok := m.panel.(*outputPager); !ok {
		return false
	}
	m.closeView(nil, true)
	return true
}

// cardAt is the tool card on a rendered line of the turn, if any.
func (e *LiveEntry) cardAt(line int) *block {
	for _, c := range e.cards {
		if c.line == line {
			return c.block
		}
	}
	return nil
}
