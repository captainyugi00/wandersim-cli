package kit

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// border builds the frame from the glyph set.
func (k *Kit) border() lipgloss.Border {
	b := k.g.Box
	return lipgloss.Border{
		Top: b.Horizontal, Bottom: b.Horizontal, Left: b.Vertical, Right: b.Vertical,
		TopLeft: b.TopLeft, TopRight: b.TopRight, BottomLeft: b.BottomLeft, BottomRight: b.BottomRight,
		MiddleLeft: b.TeeLeft, MiddleRight: b.TeeRight,
	}
}

const (
	// chromeDots is how many window dots the site draws.
	chromeDots = 3
	// chromeRows is the frame rows around a window body: top, header,
	// divider, bottom.
	chromeRows = 4
)

// Window renders the site's terminal window (body is a slot): a header with three dots,
// a centered title and a close mark, then the body. width is the outer
// width including the frame.
func (k *Kit) Window(title, body string, width int) string {
	inner := max(width-2, 0)
	dots := strings.TrimSpace(strings.Repeat(k.g.Dot+" ", chromeDots))
	left := " " + k.s.muted.Render(dots)
	right := k.s.muted.Render(k.g.Close) + " "
	header := spread(left, k.s.muted.Render(title), right, inner)

	b := k.border()
	frame := k.s.border
	top := frame.Render(b.TopLeft + strings.Repeat(b.Top, inner) + b.TopRight)
	mid := frame.Render(b.MiddleLeft + strings.Repeat(b.Top, inner) + b.MiddleRight)
	bottom := frame.Render(b.BottomLeft + strings.Repeat(b.Bottom, inner) + b.BottomRight)
	side := frame.Render(b.Left)
	sideR := frame.Render(b.Right)

	bodyLines := strings.Split(body, "\n")
	lines := make([]string, 0, len(bodyLines)+chromeRows)
	lines = append(lines, top, side+header+sideR, mid)
	for _, l := range bodyLines {
		cell := " " + l
		lines = append(lines, side+pad(cell, inner)+sideR)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

// ReceiptRow is one line of a receipt.
type ReceiptRow struct {
	Key    string
	Note   string // muted, after the key: "(running now)"
	Value  string
	Strong bool
	Rule   bool // a dashed separator instead of a row
}

// Receipt renders key/value rows aligned to width, as on the site's
// top-up calculator.
func (k *Kit) Receipt(rows []ReceiptRow, width int) string {
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Rule {
			lines = append(lines, k.Rule(width))
			continue
		}
		style := k.s.text
		if r.Strong {
			style = k.s.strong
		}
		key := style.Render(r.Key)
		if r.Note != "" {
			key += " " + k.s.muted.Render(r.Note)
		}
		lines = append(lines, spread(key, "", style.Render(r.Value), width))
	}
	return strings.Join(lines, "\n")
}

// StatusBar renders the footer: an inverted brand block on the left, the
// center slot (already styled) and a right-aligned note.
func (k *Kit) StatusBar(brand, center, right string, width int) string {
	left := k.s.inverted.Render(" " + brand + " ")
	return spread(left, center, k.s.strong.Render(right+" "), width)
}

// Spread lays out three already-styled parts on one line of width
// cells: left, centered middle, right. Header bars use it.
func (k *Kit) Spread(left, center, right string, width int) string {
	return spread(left, center, right, width)
}

// spread places left, center and right in width cells, centering the
// middle part in the remaining space and truncating nothing: if the parts
// do not fit they are simply joined.
func spread(left, center, right string, width int) string {
	lw, cw, rw := Width(left), Width(center), Width(right)
	free := width - lw - cw - rw
	if free < 0 {
		return left + center + right
	}
	before := (width-cw)/2 - lw
	before = max(0, min(before, free))
	return left + strings.Repeat(" ", before) + center + strings.Repeat(" ", free-before) + right
}

// pad right-pads s with spaces to width display cells.
func pad(s string, width int) string {
	if w := Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}
