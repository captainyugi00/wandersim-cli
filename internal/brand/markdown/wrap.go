package markdown

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// wrapper word-wraps spans to a width, keeping each piece's style, so a
// bold phrase broken across two rows stays bold on both and no escape
// sequence spans a row.
type wrapper struct {
	width int
	lines [][]span
	line  []span
	lineW int
	word  []span
	wordW int
	space []span
	gapW  int
}

// wrapSpans breaks spans into rows of at most width cells.
func wrapSpans(spans []span, width int) [][]span {
	w := wrapper{width: max(1, width)}
	for _, s := range spans {
		start := 0
		for i, r := range s.text {
			if r != ' ' && r != '\t' && r != '\n' {
				continue
			}
			w.addWord(span{text: s.text[start:i], mark: s.mark, tone: s.tone, toned: s.toned})
			w.flushWord()
			if w.lineW > 0 {
				sp := s
				sp.text = " "
				w.space = append(w.space, sp)
				w.gapW++
			}
			start = i + utf8.RuneLen(r)
		}
		w.addWord(span{text: s.text[start:], mark: s.mark, tone: s.tone, toned: s.toned})
	}
	w.flushWord()
	if len(w.line) > 0 || len(w.lines) == 0 {
		w.lines = append(w.lines, w.line)
	}
	return w.lines
}

func (w *wrapper) addWord(s span) {
	if s.text == "" {
		return
	}
	w.word = append(w.word, s)
	w.wordW += ansi.StringWidth(s.text)
}

func (w *wrapper) newline() {
	w.lines = append(w.lines, w.line)
	w.line, w.lineW = nil, 0
}

// flushWord places the pending word, after the pending space, on this
// row or the next; a word wider than a row is broken by cells.
func (w *wrapper) flushWord() {
	if w.wordW == 0 {
		return
	}
	if w.lineW > 0 && w.lineW+w.gapW+w.wordW > w.width {
		w.newline()
	}
	if w.lineW > 0 {
		w.line = append(w.line, w.space...)
		w.lineW += w.gapW
	}
	w.space, w.gapW = w.space[:0], 0
	if w.wordW <= w.width-w.lineW {
		w.line = append(w.line, w.word...)
		w.lineW += w.wordW
	} else {
		w.hardBreak()
	}
	w.word, w.wordW = w.word[:0], 0
}

// hardBreak lays a too-long word out cell by cell.
func (w *wrapper) hardBreak() {
	for _, s := range w.word {
		var b strings.Builder
		for _, r := range s.text {
			rw := ansi.StringWidth(string(r))
			if w.lineW+rw > w.width && w.lineW > 0 {
				w.pushPiece(s, b.String())
				b.Reset()
				w.newline()
			}
			b.WriteRune(r)
			w.lineW += rw
		}
		w.pushPiece(s, b.String())
	}
}

func (w *wrapper) pushPiece(s span, text string) {
	if text != "" {
		s.text = text
		w.line = append(w.line, s)
	}
}

// paintLine renders one row of spans, merging runs of the same style.
func paintLine(k *kit.Kit, row []span) string {
	var b strings.Builder
	for i := 0; i < len(row); {
		j := i + 1
		text := row[i].text
		for j < len(row) && row[j].same(row[i]) {
			text += row[j].text
			j++
		}
		s := row[i]
		s.text = text
		b.WriteString(s.paint(k))
		i = j
	}
	return b.String()
}

// spanWidth is the width of a row of spans in cells.
func spanWidth(row []span) int {
	n := 0
	for _, s := range row {
		n += ansi.StringWidth(s.text)
	}
	return n
}

// flow wraps spans to width and renders them under a first-row prefix
// and an indent for the rest (both already styled).
func flow(k *kit.Kit, spans []span, width int, prefix, indent string) []string {
	rows := wrapSpans(spans, width-kit.Width(prefix))
	out := make([]string, len(rows))
	for i, row := range rows {
		lead := indent
		if i == 0 {
			lead = prefix
		}
		out[i] = lead + paintLine(k, row)
	}
	return out
}
