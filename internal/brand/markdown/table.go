package markdown

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// align is a table column's alignment.
type align uint8

const (
	alignLeft align = iota
	alignCenter
	alignRight
)

// columnGap is the blank cells between table columns.
const columnGap = "  "

// isDelimRow reports whether line is a table's header delimiter row:
// "|---|:--:|".
func isDelimRow(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.Contains(t, "-") || strings.Trim(t, "|:- ") != "" {
		return false
	}
	for _, c := range splitCells(t) {
		if strings.Trim(strings.TrimSpace(c), ":") == "" || strings.Trim(strings.TrimSpace(c), ":-") != "" {
			return false
		}
	}
	return true
}

// isTableStart reports whether a table starts at lines[i]: a row with a
// delimiter row under it, or, while the text streams, a last line that
// starts with a pipe and is likely a header still waiting for one.
func isTableStart(lines []string, i int, open bool) bool {
	if !strings.Contains(lines[i], "|") {
		return false
	}
	if i+1 < len(lines) && isDelimRow(lines[i+1]) {
		return true
	}
	return open && i == len(lines)-1 && strings.HasPrefix(strings.TrimSpace(lines[i]), "|")
}

// tableLen is how many lines the table at lines[i] spans.
func tableLen(lines []string, i int) int {
	if i+1 >= len(lines) || !isDelimRow(lines[i+1]) {
		return 1
	}
	n := 2
	for i+n < len(lines) && strings.Contains(lines[i+n], "|") && strings.TrimSpace(lines[i+n]) != "" {
		n++
	}
	return n
}

// splitCells splits a row at pipes outside code spans and escapes.
func splitCells(row string) []string {
	t := strings.TrimSpace(row)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, "\\|") {
		t = t[:len(t)-1]
	}
	var cells []string
	start, inCode := 0, false
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '\\':
			i++
		case '`':
			inCode = !inCode
		case '|':
			if !inCode {
				cells = append(cells, t[start:i])
				start = i + 1
			}
		}
	}
	return append(cells, t[start:])
}

func alignOf(cell string) align {
	c := strings.TrimSpace(cell)
	left, right := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
	switch {
	case left && right:
		return alignCenter
	case right:
		return alignRight
	default:
		return alignLeft
	}
}

// table renders rows (header, delimiter, body) as aligned columns: a
// bold header over a dashed rule, cells truncated when the table is
// wider than the screen.
func (d *Doc) table(k *kit.Kit, rows []string, width int, base kit.Mark, open bool) []string {
	header := splitCells(rows[0])
	cols := len(header)
	aligns := make([]align, cols)
	var body []string
	if len(rows) > 1 {
		for i, c := range splitCells(rows[1]) {
			if i < cols {
				aligns[i] = alignOf(c)
			}
		}
		body = rows[2:]
	}
	grid := make([][][]span, 0, 1+len(body))
	grid = append(grid, cellSpans(header, cols, base|kit.MarkStrong, open && len(body) == 0))
	for i, r := range body {
		grid = append(grid, cellSpans(splitCells(r), cols, base, open && i == len(body)-1))
	}
	widths := make([]int, cols)
	for _, row := range grid {
		for c, cell := range row {
			widths[c] = max(widths[c], spanWidth(cell))
		}
	}
	fit(widths, width-len(columnGap)*(cols-1))
	total := len(columnGap) * (cols - 1)
	for _, w := range widths {
		total += w
	}
	out := make([]string, 0, len(grid)+1)
	for r, row := range grid {
		cells := make([]string, cols)
		for c, cell := range row {
			cells[c] = pad(k.Truncate(paintLine(k, cell), widths[c]), widths[c], aligns[c])
		}
		out = append(out, strings.TrimRight(strings.Join(cells, columnGap), " "))
		if r == 0 {
			out = append(out, k.Rule(min(total, width)))
		}
	}
	return out
}

// cellSpans parses a row's cells, padding or cutting them to cols.
func cellSpans(cells []string, cols int, base kit.Mark, open bool) [][]span {
	out := make([][]span, cols)
	for c := range cols {
		if c < len(cells) {
			out[c] = inline(strings.TrimSpace(cells[c]), base, open && c == len(cells)-1)
		}
	}
	return out
}

// fit narrows the widest columns until the total fits avail, leaving
// every column at least one cell.
func fit(widths []int, avail int) {
	sum := 0
	widest := 0
	for _, w := range widths {
		sum += w
		widest = max(widest, w)
	}
	if sum <= avail {
		return
	}
	// The largest cap under which the capped widths fit.
	limit := 1
	for c := widest; c >= 1; c-- {
		n := 0
		for _, w := range widths {
			n += min(w, c)
		}
		if n <= avail {
			limit = c
			break
		}
	}
	for i, w := range widths {
		widths[i] = max(1, min(w, limit))
	}
}

// pad aligns styled s in width cells.
func pad(s string, width int, a align) string {
	free := max(0, width-kit.Width(s))
	switch a {
	case alignRight:
		return strings.Repeat(" ", free) + s
	case alignCenter:
		return strings.Repeat(" ", free/2) + s + strings.Repeat(" ", free-free/2)
	case alignLeft:
	}
	return s + strings.Repeat(" ", free)
}
