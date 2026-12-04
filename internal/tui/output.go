package tui

import (
	"bytes"
	"fmt"
	"io/fs"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/output"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// OutputFile is how each tool's output shows under its call, relative
// to the asset root.
const OutputFile = "output.json"

// OutputFrom is which end of a tool's output its preview shows.
type OutputFrom uint8

// Ends of output.
const (
	// OutputNone shows no output.
	OutputNone OutputFrom = iota
	// OutputHead shows the first lines, as for a file or a search.
	OutputHead
	// OutputTail shows the last lines, as for a command.
	OutputTail
)

var outputFroms = enum.New[OutputFrom]("output end", "none", "head", "tail")

func (f OutputFrom) String() string                { return outputFroms.Name(f) }
func (f *OutputFrom) UnmarshalText(b []byte) error { return outputFroms.Unmarshal(f, b) }

// ToolOutput is how one tool's output shows under its call.
type ToolOutput struct {
	From OutputFrom `json:"from"`
	// Lines is how many lines the preview shows; zero means
	// ui.output.preview_lines.
	Lines int `json:"lines"`
	// Summary, a format of the line count, leads the preview of a call
	// that succeeded, such as "%d matches"; empty leads with none.
	Summary string `json:"summary"`
	// SummaryOne is Summary for a single line, such as "%d match".
	SummaryOne string `json:"summary_one"`
}

// count formats n with one when it is 1, with many otherwise.
func count(n int, one, many string, args ...any) string {
	format := many
	if n == 1 && one != "" {
		format = one
	}
	return fmt.Sprintf(format, append([]any{n}, args...)...)
}

// Outputs are the tools whose output shows, by name. A tool not listed
// shows none.
type Outputs map[domain.ToolName]ToolOutput

// LoadOutputs decodes the per-tool output previews.
func LoadOutputs(fsys fs.FS) (Outputs, error) {
	var o Outputs
	if err := decodeStrict(fsys, OutputFile, &o); err != nil {
		return nil, err
	}
	for name, spec := range o {
		if spec.Lines < 0 {
			return nil, fmt.Errorf("tui: %s: %s: lines must not be negative", OutputFile, name)
		}
	}
	return o, nil
}

// callOutput is what a tool card knows of its call's output: the
// output streamed so far while it runs, then its result.
type callOutput struct {
	// live is the streamed output, at most ui.output.max_bytes of its
	// newest; stderr marks its error stream's bytes, and cut counts the
	// lines dropped from its front.
	live   []byte
	stderr []domain.Span
	cut    int
	res    *domain.ToolResult
	// open shows the whole output inline.
	open bool
	// rev counts changes; cache keeps the rendered lines.
	rev   uint64
	cache blockLines
}

// add appends streamed output, keeping the newest limit bytes.
func (o *callOutput) add(text string, stderr bool, limit int) {
	from := len(o.live)
	o.live = append(o.live, text...)
	if stderr && text != "" {
		if n := len(o.stderr); n > 0 && o.stderr[n-1].To == from {
			o.stderr[n-1].To = len(o.live)
		} else {
			o.stderr = append(o.stderr, domain.Span{From: from, To: len(o.live)})
		}
	}
	if over := len(o.live) - limit; limit > 0 && over > 0 {
		o.cut += bytes.Count(o.live[:over], []byte{'\n'})
		o.live = append(o.live[:0], o.live[over:]...)
		kept := o.stderr[:0]
		for _, s := range o.stderr {
			if s.To > over {
				kept = append(kept, domain.Span{From: max(0, s.From-over), To: s.To - over})
			}
		}
		o.stderr = kept
	}
	o.rev++
}

// settle records the call's result; the streamed output gives way to it.
func (o *callOutput) settle(res domain.ToolResult) {
	o.res = &res
	o.live, o.stderr, o.cut = nil, nil, 0
	o.rev++
}

// outputText is the output a card shows: the command's text and where
// its stderr is, a note the tool added, such as why it failed, and the
// lines dropped before the text.
type outputText struct {
	text   string
	stderr []domain.Span
	note   string
	cut    int
	exit   int
	done   bool
	failed bool
}

// text is the output to show: the result's once it landed, the stream
// until then. A failed call's text is all in the error style, unless
// the result says which of it went to stderr.
func (o *callOutput) text() outputText {
	r := o.res
	if r == nil {
		return outputText{text: string(o.live), stderr: o.stderr, cut: o.cut}
	}
	v := outputText{text: r.Content, done: true, failed: r.IsError}
	switch {
	case r.Output != nil && r.Output.Len <= len(r.Content):
		v.text, v.stderr, v.exit = r.Content[:r.Output.Len], r.Output.Stderr, r.Output.Exit
		v.note = strings.TrimSpace(r.Content[r.Output.Len:])
	case r.IsError:
		v.stderr = []domain.Span{{To: len(r.Content)}}
	}
	return v
}

// lines is how many lines the text has, those dropped included.
func (v outputText) lines() int { return output.Count(v.text) + v.cut }

// outputSpec is how a card's tool shows its output; false when it
// shows none.
func (e *LiveEntry) outputSpec(t toolCard) (ToolOutput, bool) {
	spec, ok := e.outputs[t.call.Name]
	return spec, ok && spec.From != OutputNone
}

// previewRows is how many lines a collapsed preview of spec shows.
func (e *LiveEntry) previewRows(spec ToolOutput) int {
	if spec.Lines > 0 {
		return spec.Lines
	}
	return e.ui.Output.PreviewLines
}

// expandable reports whether ctrl+o changes what the card shows: its
// output is open, or longer than its preview.
func (e *LiveEntry) expandable(b *block) bool {
	spec, ok := e.outputSpec(b.card)
	if !ok {
		return false
	}
	return b.card.out.open || b.card.out.text().lines() > e.previewRows(spec)
}

// toggleOutput opens or folds a card's output inline. It reports false,
// changing nothing, when the output is too long to open inline.
func (e *LiveEntry) toggleOutput(b *block) bool {
	o := &b.card.out
	if !o.open && o.text().lines() > e.ui.Output.MaxInline {
		return false
	}
	o.open = !o.open
	o.rev++
	e.touch()
	return true
}

// outputOptions are the cleaning bounds, with the kit's ellipsis.
func outputOptions(k *kit.Kit, ui config.UI) output.Options {
	return output.Options{TabWidth: ui.TabWidth, MaxLineRunes: ui.Output.MaxLineRunes, Ellipsis: k.Glyphs().Ellipsis}
}

// outputLines are a card's output under it, rendered once per change,
// width, kit and fold.
func (e *LiveEntry) outputLines(k *kit.Kit, b *block, width int) []string {
	spec, ok := e.outputSpec(b.card)
	if !ok {
		return nil
	}
	o := &b.card.out
	return o.cache.get(k, width, blockKey{rev: o.rev, open: o.open}, func() []string {
		return e.renderOutput(k, o, spec, width)
	})
}

// renderOutput renders a card's output: a collapsed preview, its last
// lines or its first, with how many more there are, or all of it when
// open; the tool's note and a failed command's exit status follow.
func (e *LiveEntry) renderOutput(k *kit.Kit, o *callOutput, spec ToolOutput, width int) []string {
	v := o.text()
	opts := outputOptions(k, e.ui)
	lead, indent := output.Gutter(k)
	shape := output.Shape{Lead: lead, Indent: indent}
	total := v.lines()
	var lines []output.Line
	switch {
	case !v.done && total == 0:
		// Running and silent so far: nothing to show yet.
		return []string{}
	case v.done && !v.failed && total == 0:
		lines = append(lines, output.Line{Text: e.text.OutputEmpty, Note: true})
		return output.Render(k, lines, width, shape)
	}
	if spec.Summary != "" && v.done && !v.failed {
		lines = append(lines, output.Line{Text: count(total, spec.SummaryOne, spec.Summary)})
	}
	rows := e.previewRows(spec)
	switch {
	case o.open:
		lines = append(lines, output.Head(v.text, v.stderr, e.ui.Output.MaxLines, opts)...)
		if total > rows {
			shape.More = fmt.Sprintf(e.text.OutputCollapse, e.outputKey)
		}
	case spec.From == OutputTail:
		body := output.Tail(v.text, v.stderr, rows, opts)
		lines = append(lines, body...)
		if hidden := total - len(body); hidden > 0 {
			shape.More, shape.Above = count(hidden, e.text.OutputMoreOne, e.text.OutputMore, e.outputKey), true
		}
	default:
		body := output.Head(v.text, v.stderr, rows, opts)
		lines = append(lines, body...)
		if hidden := total - len(body); hidden > 0 {
			shape.More = count(hidden, e.text.OutputMoreOne, e.text.OutputMore, e.outputKey)
		}
	}
	for _, l := range output.Head(v.note, nil, e.ui.Output.PreviewLines, opts) {
		lines = append(lines, output.Line{Text: l.Text, Err: v.failed, Note: !v.failed})
	}
	if v.failed && v.note == "" && v.exit > 0 {
		lines = append(lines, output.Line{Text: fmt.Sprintf(e.text.OutputExit, v.exit), Err: true})
	}
	return output.Render(k, lines, width, shape)
}
