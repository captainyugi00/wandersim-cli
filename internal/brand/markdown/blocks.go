package markdown

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// Markdown syntax limits, from CommonMark.
const (
	// maxIndent is the most spaces a block marker may be indented.
	maxIndent = 3
	// fenceMin is the shortest code fence.
	fenceMin = 3
	// maxHeading is the deepest heading level.
	maxHeading = 6
	// maxOrdinal is the most digits of an ordered list number.
	maxOrdinal = 9
	// ruleMin is the fewest marks of a thematic break.
	ruleMin = 3
	// strongHeading is the deepest heading drawn in the primary color;
	// deeper ones are bold text under a section mark.
	strongHeading = 2
)

// bareMarkup is every character that can begin block markup without
// text yet: a line of only these is held back while it arrives.
const bareMarkup = "#-*_+>|=~`:.) 0123456789"

// isBareMarkup reports whether line is markup that has not reached its
// text yet: "**", "- ", "|---", "1.". A line of digits alone is text.
func isBareMarkup(line string) bool {
	t := strings.TrimSpace(line)
	return t != "" && strings.Trim(t, bareMarkup) == "" && strings.Trim(t, "0123456789") != ""
}

// leading counts the spaces line starts with.
func leading(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// fenceOf returns the fence run a line opens with ("```", "~~~~"), or "".
func fenceOf(line string) string {
	if leading(line) > maxIndent {
		return ""
	}
	t := strings.TrimLeft(line, " ")
	if t == "" || (t[0] != '`' && t[0] != '~') {
		return ""
	}
	n := runLen(t, 0, t[0])
	if n < fenceMin {
		return ""
	}
	if t[0] == '`' && strings.Contains(t[n:], "`") {
		return ""
	}
	return t[:n]
}

func isFence(line string) bool { return fenceOf(line) != "" }

// closesFence reports whether line closes the fence that opens block.
func closesFence(block, line string) bool {
	first, _, _ := strings.Cut(block, "\n")
	open := fenceOf(first)
	t := strings.TrimSpace(line)
	return leading(line) <= maxIndent && t != "" && strings.Trim(t, open[:1]) == "" && len(t) >= len(open)
}

// fence renders a fenced code block in window chrome, highlighted for
// the language its info string names.
func (d *Doc) fence(k *kit.Kit, text string, closed bool, width int, open bool) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	opener := lines[0]
	indent := leading(opener)
	run := fenceOf(opener)
	info := strings.TrimSpace(strings.TrimLeft(opener, " ")[len(run):])
	body := lines[1:]
	switch n := len(body); {
	case closed && n > 0:
		body = body[:n-1]
	case n > 0 && strings.TrimSpace(body[n-1]) != "" && strings.Trim(strings.TrimSpace(body[n-1]), run[:1]) == "":
		// A closing fence still arriving, or one the text ended on.
		body = body[:n-1]
	case n > 0 && open && body[n-1] == "":
		// The newline after the last code line, before more arrives.
		body = body[:n-1]
	}
	lx := d.r.lexicon()
	lang := lx.lookup(info)
	inner := max(1, width-windowFrame)
	rows := make([]string, len(body))
	inComment := false
	for i, l := range body {
		l = d.r.expand(trimIndent(l, indent))
		var spans []span
		spans, inComment = lang.highlight(l, inComment)
		rows[i] = k.Truncate(paintLine(k, spans), inner)
	}
	return window(k, lx.title(info), strings.Join(rows, "\n"), width)
}

// window draws code in window chrome. On a screen too narrow for the
// header the title goes first, then the header is cut.
func window(k *kit.Kit, title, body string, width int) []string {
	out := strings.Split(k.Window(title, body, width), "\n")
	if kit.Width(out[1]) <= width {
		return out
	}
	out = strings.Split(k.Window("", body, width), "\n")
	for i, l := range out {
		out[i] = k.Truncate(l, width)
	}
	return out
}

// windowFrame is the cells a window's frame and body margin take.
const windowFrame = 3

// trimIndent removes up to n leading spaces.
func trimIndent(s string, n int) string {
	return s[min(n, leading(s)):]
}

// flow renders the blocks of a segment: headings, rules, tables, quotes,
// lists and paragraphs. pending says the last line is still arriving.
func (d *Doc) flow(k *kit.Kit, lines []string, width int, base kit.Mark, open, pending bool) []string {
	var out []string
	var stack []int // indents of the open list levels
	last := len(lines) - 1
	for i := 0; i < len(lines); {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			i++
			continue
		}
		openPart := open && i == last && pending
		if _, ok := listItem(line); !ok {
			stack = stack[:0]
		}
		switch {
		case headingLevel(line) > 0:
			out = append(out, d.heading(k, line, width, base, openPart)...)
			i++
		case isRule(line):
			out = append(out, k.Rule(width))
			i++
		case isTableStart(lines, i, open):
			n := tableLen(lines, i)
			out = append(out, d.table(k, lines[i:i+n], width, base, open && i+n > last)...)
			i += n
		case isQuote(line):
			j := i
			var inner []string
			for j < len(lines) && isQuote(lines[j]) {
				inner = append(inner, unquote(lines[j]))
				j++
			}
			gutter := k.Paint(kit.ToneDim, k.Glyphs().Box.Vertical) + " "
			for _, l := range d.flow(k, inner, width-kit.Width(gutter), base|kit.MarkMuted|kit.MarkEmphasis, open, pending && j > last) {
				out = append(out, gutter+l)
			}
			i = j
		default:
			if item, ok := listItem(line); ok {
				j := i + 1
				text := item.text
				for j < len(lines) && continues(lines[j]) && leading(lines[j]) > item.indent {
					text += " " + strings.TrimSpace(lines[j])
					j++
				}
				out = append(out, d.item(k, item, text, &stack, width, base, open && j > last)...)
				i = j
				continue
			}
			j := i + 1
			for j < len(lines) && continues(lines[j]) {
				j++
			}
			parts := make([]string, 0, j-i)
			for _, l := range lines[i:j] {
				parts = append(parts, strings.TrimSpace(l))
			}
			out = append(out, flow(k, inline(strings.Join(parts, " "), base, openPart || (open && j > last)), width, "", "")...)
			i = j
		}
	}
	return out
}

// continues reports whether line carries on the paragraph above it,
// rather than starting a block of its own.
func continues(line string) bool {
	if strings.TrimSpace(line) == "" || headingLevel(line) > 0 || isRule(line) || isQuote(line) || isFence(line) {
		return false
	}
	_, item := listItem(line)
	return !item
}

func headingLevel(line string) int {
	if leading(line) > maxIndent {
		return 0
	}
	t := strings.TrimLeft(line, " ")
	n := runLen(t, 0, '#')
	if n == 0 || n > maxHeading || (n < len(t) && t[n] != ' ') {
		return 0
	}
	return n
}

// heading renders a heading: levels one and two bold in the primary
// color, deeper ones bold under the site's section mark.
func (d *Doc) heading(k *kit.Kit, line string, width int, base kit.Mark, open bool) []string {
	level := headingLevel(line)
	text := strings.TrimSpace(strings.TrimLeft(line, " ")[level:])
	if t := strings.TrimRight(text, "#"); strings.HasSuffix(t, " ") || t == "" {
		text = strings.TrimSpace(t)
	}
	if level <= strongHeading {
		return flow(k, inline(text, base|kit.MarkHeading, open), width, "", "")
	}
	prefix := k.Paint(kit.ToneMuted, k.Glyphs().Section) + " "
	return flow(k, inline(text, base|kit.MarkStrong, open), width, prefix, strings.Repeat(" ", kit.Width(prefix)))
}

func isRule(line string) bool {
	t := strings.ReplaceAll(strings.TrimSpace(line), " ", "")
	if leading(line) > maxIndent || len(t) < ruleMin {
		return false
	}
	return (t[0] == '-' || t[0] == '*' || t[0] == '_') && strings.Trim(t, t[:1]) == ""
}

func isQuote(line string) bool {
	return leading(line) <= maxIndent && strings.HasPrefix(strings.TrimLeft(line, " "), ">")
}

func unquote(line string) string {
	t := strings.TrimLeft(line, " ")[1:]
	return strings.TrimPrefix(t, " ")
}

// listMark is a parsed list item line.
type listMark struct {
	indent  int
	ordinal string // "3." for ordered items, "" for bullets
	text    string
}

func listItem(line string) (listMark, bool) {
	indent := leading(line)
	t := line[indent:]
	if t == "" {
		return listMark{}, false
	}
	var marker int
	ordinal := ""
	switch t[0] {
	case '-', '*', '+':
		marker = 1
	default:
		n := 0
		for n < len(t) && n < maxOrdinal && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 0 || n >= len(t) || (t[n] != '.' && t[n] != ')') {
			return listMark{}, false
		}
		marker = n + 1
		ordinal = t[:marker]
	}
	rest := t[marker:]
	if rest != "" && rest[0] != ' ' {
		return listMark{}, false
	}
	if isRule(line) {
		return listMark{}, false
	}
	return listMark{indent: indent, ordinal: ordinal, text: strings.TrimSpace(rest)}, true
}

// item renders one list item, nested by its indent relative to the
// items above it.
func (d *Doc) item(k *kit.Kit, it listMark, text string, stack *[]int, width int, base kit.Mark, open bool) []string {
	for len(*stack) > 0 && (*stack)[len(*stack)-1] > it.indent {
		*stack = (*stack)[:len(*stack)-1]
	}
	if len(*stack) == 0 || (*stack)[len(*stack)-1] < it.indent {
		*stack = append(*stack, it.indent)
	}
	depth := len(*stack) - 1
	marker := k.Glyphs().Bullet
	if it.ordinal != "" {
		marker = it.ordinal
	}
	lead := strings.Repeat(" ", depth*kit.Width(marker+" "))
	prefix := lead + k.Paint(kit.ToneMuted, marker) + " "
	indent := strings.Repeat(" ", kit.Width(prefix))
	return flow(k, inline(text, base, open), width, prefix, indent)
}
