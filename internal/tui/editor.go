package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// tabWidth is how many spaces a pasted tab becomes; the prompt has no tab
// stops.
const tabWidth = 4

// Editor is the multi-line prompt buffer. It works on runes; rendering
// wraps by display width.
type Editor struct {
	buf []rune
	cur int
}

// Value returns the text.
func (e *Editor) Value() string { return string(e.buf) }

// Empty reports whether there is no text.
func (e *Editor) Empty() bool { return len(e.buf) == 0 }

// SetValue replaces the text and puts the cursor at the end.
func (e *Editor) SetValue(s string) {
	e.buf = []rune(clean(s))
	e.cur = len(e.buf)
}

// Reset clears the text.
func (e *Editor) Reset() { e.buf, e.cur = e.buf[:0], 0 }

// clean normalises pasted text: CRLF and CR become LF, tabs spaces, and
// other control characters are dropped.
func clean(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ReplaceAll(s, "\t", strings.Repeat(" ", tabWidth))
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// Insert types s at the cursor.
func (e *Editor) Insert(s string) {
	r := []rune(clean(s))
	e.buf = append(e.buf[:e.cur], append(r, e.buf[e.cur:]...)...)
	e.cur += len(r)
}

// Backspace deletes the rune before the cursor.
func (e *Editor) Backspace() {
	if e.cur > 0 {
		e.buf = append(e.buf[:e.cur-1], e.buf[e.cur:]...)
		e.cur--
	}
}

// Delete deletes the rune under the cursor.
func (e *Editor) Delete() {
	if e.cur < len(e.buf) {
		e.buf = append(e.buf[:e.cur], e.buf[e.cur+1:]...)
	}
}

// DeleteWord deletes back to the start of the previous word.
func (e *Editor) DeleteWord() {
	start := e.wordLeft()
	e.buf = append(e.buf[:start], e.buf[e.cur:]...)
	e.cur = start
}

// Left and Right move one rune.
func (e *Editor) Left()  { e.cur = max(0, e.cur-1) }
func (e *Editor) Right() { e.cur = min(len(e.buf), e.cur+1) }

// WordLeft and WordRight jump over a word and the space before it.
func (e *Editor) WordLeft() { e.cur = e.wordLeft() }

func (e *Editor) WordRight() {
	i := e.cur
	for i < len(e.buf) && unicode.IsSpace(e.buf[i]) {
		i++
	}
	for i < len(e.buf) && !unicode.IsSpace(e.buf[i]) {
		i++
	}
	e.cur = i
}

func (e *Editor) wordLeft() int {
	i := e.cur
	for i > 0 && unicode.IsSpace(e.buf[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(e.buf[i-1]) {
		i--
	}
	return i
}

// lineStart and lineEnd bound the logical line holding position i.
func (e *Editor) lineStart(i int) int {
	for i > 0 && e.buf[i-1] != '\n' {
		i--
	}
	return i
}

func (e *Editor) lineEnd(i int) int {
	for i < len(e.buf) && e.buf[i] != '\n' {
		i++
	}
	return i
}

// Home and End move to the start and end of the current line.
func (e *Editor) Home() { e.cur = e.lineStart(e.cur) }
func (e *Editor) End()  { e.cur = e.lineEnd(e.cur) }

// Up moves to the previous logical line, keeping the column. It reports
// false on the first line, so the caller can recall history instead.
func (e *Editor) Up() bool {
	start := e.lineStart(e.cur)
	if start == 0 {
		return false
	}
	col := e.cur - start
	prev := e.lineStart(start - 1)
	e.cur = min(prev+col, start-1)
	return true
}

// Down moves to the next logical line, keeping the column. It reports
// false on the last line.
func (e *Editor) Down() bool {
	end := e.lineEnd(e.cur)
	if end == len(e.buf) {
		return false
	}
	col := e.cur - e.lineStart(e.cur)
	next := end + 1
	e.cur = min(next+col, e.lineEnd(next))
	return true
}

// row is one visual row: buf[start:end], first when it opens a logical
// line.
type row struct {
	start, end int
	first      bool
}

// rows wraps the buffer into rows of at most width cells. One cell stays
// free on every row for a caret at the end of a line.
func (e *Editor) rows(width int) []row {
	avail := max(1, width-1)
	out := []row{{first: true}}
	cells := 0
	for i, r := range e.buf {
		cur := &out[len(out)-1]
		if r == '\n' {
			cur.end = i
			out = append(out, row{start: i + 1, end: i + 1, first: true})
			cells = 0
			continue
		}
		w := ansi.StringWidth(string(r))
		if cells+w > avail {
			cur.end = i
			out = append(out, row{start: i, end: i})
			cells = 0
			cur = &out[len(out)-1]
		}
		cur.end = i + 1
		cells += w
	}
	return out
}

// editorView is what the prompt renders: prefix glyphs, placeholder and
// caret state.
type editorView struct {
	prefix, cont string // first-line and continuation prefixes, styled
	placeholder  string
	caretOn      bool
	maxRows      int
}

// Render draws the prompt in width cells, at most v.maxRows rows, keeping
// the caret's row in view.
func (e *Editor) Render(k *kit.Kit, width int, v editorView) []string {
	pw := kit.Width(v.prefix)
	inner := max(1, width-pw)
	if e.Empty() {
		// The hint sits dim after the caret and a space, never under it.
		hint := k.Truncate(v.placeholder, max(0, inner-2))
		return []string{v.prefix + k.CaretOver(" ", v.caretOn) + " " + k.Paint(kit.ToneDim, hint)}
	}
	rows := e.rows(inner)
	caretRow := 0
	for i, r := range rows {
		if e.cur >= r.start && e.cur <= r.end {
			caretRow = i
			if e.cur < r.end || i == len(rows)-1 || rows[i+1].first {
				break
			}
		}
	}
	first := max(0, min(caretRow-v.maxRows+1, len(rows)-v.maxRows))
	last := min(len(rows), first+v.maxRows)
	out := make([]string, 0, last-first)
	for i := first; i < last; i++ {
		r := rows[i]
		prefix := v.cont
		if i == 0 {
			prefix = v.prefix
		}
		var b strings.Builder
		b.WriteString(prefix)
		if i != caretRow {
			b.WriteString(k.Paint(kit.ToneText, string(e.buf[r.start:r.end])))
		} else {
			b.WriteString(k.Paint(kit.ToneText, string(e.buf[r.start:e.cur])))
			under, rest := " ", ""
			if e.cur < r.end {
				under, rest = string(e.buf[e.cur]), string(e.buf[e.cur+1:r.end])
			}
			b.WriteString(k.CaretOver(under, v.caretOn))
			b.WriteString(k.Paint(kit.ToneText, rest))
		}
		out = append(out, b.String())
	}
	return out
}
