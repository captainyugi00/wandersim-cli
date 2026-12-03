// Package markdown renders assistant answers as they stream: headings,
// emphasis, inline code, lists, links, block quotes, tables, and fenced
// code in the site's window chrome with syntax colors from the theme.
//
// A Doc splits its text into segments at blank lines and code fences.
// Once a segment is followed by more text it cannot change, so its
// rendered lines are cached; each new token re-renders only the open
// segment at the end. The open segment is drawn optimistically: a code
// span, emphasis or link that has opened but not closed is styled to the
// end of the text with its markers hidden, an unclosed fence is a window
// that grows, and a trailing line of bare markup ("**", "--", "|--") is
// held back until it means something. Text therefore never jumps between
// raw markers and styled output as tokens arrive.
package markdown

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// Renderer holds what every document shares: the highlighting lexicon
// and the tab width of code blocks. A nil Renderer renders without
// highlighting.
type Renderer struct {
	lex *Lexicon
	tab string
}

// New returns a renderer. tabWidth is the columns a tab in code takes.
func New(lex *Lexicon, tabWidth int) *Renderer {
	return &Renderer{lex: lex, tab: strings.Repeat(" ", max(1, tabWidth))}
}

func (r *Renderer) lexicon() *Lexicon {
	if r == nil {
		return nil
	}
	return r.lex
}

func (r *Renderer) expand(s string) string {
	tab := " "
	if r != nil {
		tab = r.tab
	}
	return strings.ReplaceAll(s, "\t", tab)
}

// Render renders complete markdown text in one go.
func (r *Renderer) Render(k *kit.Kit, text string, width int) []string {
	d := r.Doc()
	d.Append(text)
	d.Finish()
	return d.Lines(k, width)
}

// Doc returns an empty document.
func (r *Renderer) Doc() *Doc { return &Doc{r: r} }

type segKind uint8

const (
	segFlow segKind = iota
	segFence
)

// segment is a run of blocks between blank lines, or one fenced code
// block, as a byte range of the source.
type segment struct {
	kind       segKind
	start, end int
	closed     bool // a fence whose closing line has arrived
	// The cached render of a final segment.
	kit   *kit.Kit
	width int
	lines []string
}

// Doc is one streamed answer. Append and Finish change it; Lines only
// renders, filling caches.
type Doc struct {
	r   *Renderer
	src strings.Builder
	// done are the final segments; tail is the open one, if any.
	done []segment
	tail *segment
	// from is where scanning resumes: the start of the open segment.
	from     int
	finished bool
}

// Append adds streamed text.
func (d *Doc) Append(s string) {
	d.src.WriteString(s)
	d.scan()
}

// Finish marks the text complete, so nothing is held back or drawn
// optimistically any more.
func (d *Doc) Finish() { d.finished = true }

// Text is the source so far.
func (d *Doc) Text() string { return d.src.String() }

// scan splits the text after from into segments, moving those that can
// no longer change into done.
func (d *Doc) scan() {
	src := d.src.String()
	var cur *segment
	end := func(at int) {
		if cur != nil {
			cur.end = at
			d.done = append(d.done, *cur)
			cur = nil
		}
	}
	for pos := d.from; pos < len(src); {
		lineEnd, next, complete := len(src), len(src), false
		if nl := strings.IndexByte(src[pos:], '\n'); nl >= 0 {
			lineEnd, next, complete = pos+nl, pos+nl+1, true
		}
		line := src[pos:lineEnd]
		switch {
		case cur != nil && cur.kind == segFence:
			if complete && closesFence(src[cur.start:], line) {
				cur.closed = true
				end(lineEnd)
				d.from = next
			}
		case isFence(line):
			end(trimNewline(src, pos))
			cur = &segment{kind: segFence, start: pos}
			d.from = pos
		case strings.TrimSpace(line) == "":
			if complete {
				end(trimNewline(src, pos))
				d.from = next
			}
		case cur == nil:
			cur = &segment{kind: segFlow, start: pos}
			d.from = pos
		}
		pos = next
	}
	if cur != nil {
		cur.end = len(src)
	}
	d.tail = cur
}

// trimNewline is the end of a segment that stops before the line at
// pos: without the newline before it.
func trimNewline(src string, pos int) int {
	if pos > 0 && src[pos-1] == '\n' {
		return pos - 1
	}
	return pos
}

// Lines renders the document at width.
func (d *Doc) Lines(k *kit.Kit, width int) []string {
	src := d.src.String()
	var out []string
	add := func(lines []string) {
		if len(lines) == 0 {
			return
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, lines...)
	}
	for i := range d.done {
		s := &d.done[i]
		if s.lines == nil || s.kit != k || s.width != width {
			s.lines, s.kit, s.width = d.render(k, src, s, width, false), k, width
		}
		add(s.lines)
	}
	if d.tail != nil {
		add(d.render(k, src, d.tail, width, !d.finished))
	}
	return out
}

func (d *Doc) render(k *kit.Kit, src string, s *segment, width int, open bool) []string {
	text := src[s.start:s.end]
	if s.kind == segFence {
		return d.fence(k, text, s.closed, width, open)
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	// The last line is still arriving when the open text does not end
	// with a newline.
	pending := open && !strings.HasSuffix(text, "\n")
	if pending && isBareMarkup(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
		pending = false
	}
	return d.flow(k, lines, width, 0, open, pending)
}
