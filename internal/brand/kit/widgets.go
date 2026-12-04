package kit

import (
	"math"
	"strings"
)

// Variant distinguishes the filled and outline forms of chips and buttons.
type Variant uint8

// Variants.
const (
	Filled Variant = iota
	Outline
)

// Chip renders an inline tag, inverted as on the site ("abliterated").
func (k *Kit) Chip(label string, v Variant) string {
	style := k.s.chip
	if v == Outline {
		style = k.s.chipOutline
	}
	return style.Render(" " + label + " ")
}

// Button renders "[ label ]": filled (primary action) or outline.
func (k *Kit) Button(label string, v Variant) string {
	text := k.g.ButtonOpen + label + k.g.ButtonClose
	if v == Filled {
		return k.s.inverted.Render(text)
	}
	return k.s.strong.Render(text)
}

// Bar renders a horizontal bar of width cells filled to fraction (0..1),
// like the site's output-price bars.
func (k *Kit) Bar(fraction float64, width int) string {
	if width <= 0 {
		return ""
	}
	full := barFill(fraction, width)
	return k.s.barFull.Render(strings.Repeat(k.g.Bar.Full, full)) +
		k.s.barEmpty.Render(strings.Repeat(k.g.Bar.Empty, width-full))
}

// PlainBar is Bar without colors, for text that sits on a selection bar.
func (k *Kit) PlainBar(fraction float64, width int) string {
	if width <= 0 {
		return ""
	}
	full := barFill(fraction, width)
	return strings.Repeat(k.g.Bar.Full, full) + strings.Repeat(k.g.Bar.Empty, width-full)
}

// DiffBar renders a change bar like GitHub's: one cell per changed line
// up to width, split between added and removed lines in proportion,
// and empty cells for the rest.
func (k *Kit) DiffBar(added, removed, width int) string {
	plus, minus, empty := diffCells(added, removed, width)
	return k.s.added.Render(strings.Repeat(k.g.Bar.Full, plus)) +
		k.s.removed.Render(strings.Repeat(k.g.Bar.Full, minus)) +
		k.s.barEmpty.Render(strings.Repeat(k.g.Bar.Empty, empty))
}

// PlainDiffBar is DiffBar without colors, for a selection bar.
func (k *Kit) PlainDiffBar(added, removed, width int) string {
	plus, minus, empty := diffCells(added, removed, width)
	return strings.Repeat(k.g.Bar.Full, plus+minus) + strings.Repeat(k.g.Bar.Empty, empty)
}

// diffCells splits a change bar of width cells.
func diffCells(added, removed, width int) (plus, minus, empty int) {
	if width <= 0 {
		return 0, 0, 0
	}
	total := max(0, added) + max(0, removed)
	filled := min(total, width)
	if total > 0 {
		plus = barFill(float64(added)/float64(total), filled)
	}
	return plus, filled - plus, width - filled
}

func barFill(fraction float64, width int) int {
	return int(math.Round(max(0, min(1, fraction)) * float64(width)))
}

// Option is one choice in a Select.
type Option struct {
	Label  string
	Detail string
	// Tag, if set, is a dim note after the label, such as a command
	// that waits for the running turn.
	Tag string
}

// Select is a prompt with a list of options, as in `wandersim init`.
type Select struct {
	Question string
	Hint     string
	// Position, if set, says where the cursor is in a longer list
	// (see [Kit.Position]); it follows the hint.
	Position string
	Options  []Option
	Cursor   int
	Width    int
}

// Select renders the question line and the options, the one under the
// cursor on an inverted bar with the select glyph.
func (k *Kit) Select(s Select) string {
	var b strings.Builder
	b.WriteString(k.s.muted.Render(k.g.Question) + " " + k.s.strong.Render(s.Question))
	if s.Hint != "" {
		b.WriteString(" " + k.s.muted.Render("("+s.Hint+")"))
	}
	if s.Position != "" {
		b.WriteString(" " + k.s.dim.Render(s.Position))
	}
	for i, o := range s.Options {
		b.WriteByte('\n')
		b.WriteString(k.option(o, i == s.Cursor, s.Width))
	}
	return b.String()
}

// option renders one Select row. The selected bar is one plain run of
// text; elsewhere the tag is dim between the label and the detail.
func (k *Kit) option(o Option, selected bool, width int) string {
	detail := ""
	if o.Detail != "" {
		detail = " " + k.g.Separator + " " + o.Detail
	}
	if o.Tag == "" || selected {
		label := o.Label
		if o.Tag != "" {
			label += " (" + o.Tag + ")"
		}
		return k.Row(label+detail, selected, width)
	}
	return k.Row(o.Label, false, width) + k.s.dim.Render(" ("+o.Tag+")") + k.s.text.Render(detail)
}

// Row renders one selectable line. The selected one sits on an inverted
// bar, width cells wide, behind the select glyph; the others are
// indented to match. Pass plain text: the bar's colors replace any
// styling.
func (k *Kit) Row(text string, selected bool, width int) string {
	if selected {
		line := k.g.Select + " " + text
		return k.s.selected.Width(max(width, Width(line))).Render(line)
	}
	return k.s.text.Render(strings.Repeat(" ", Width(k.g.Select)) + " " + text)
}

// Node is one entry in a Tree. A node with children is a folder.
type Node struct {
	Label    string
	Suffix   string // rendered after the label, e.g. a chip or "(10)"
	Open     bool
	Children []Node
}

// Tree renders nodes with branch glyphs and folder markers, like the
// site's model list.
func (k *Kit) Tree(nodes []Node) string {
	var lines []string
	k.tree(&lines, nodes, "")
	return strings.Join(lines, "\n")
}

func (k *Kit) tree(lines *[]string, nodes []Node, prefix string) {
	for i, n := range nodes {
		last := i == len(nodes)-1
		branch, next := k.g.Tree.Branch, k.g.Tree.Pipe
		if last {
			branch, next = k.g.Tree.Last, k.g.Tree.Space
		}
		label := k.s.text.Render(n.Label)
		if len(n.Children) > 0 {
			marker := k.g.Tree.Closed
			if n.Open {
				marker = k.g.Tree.Open
			}
			label = k.s.muted.Render(marker) + k.s.strong.Render(n.Label)
		}
		if n.Suffix != "" {
			label += " " + n.Suffix
		}
		*lines = append(*lines, k.s.dim.Render(prefix+branch)+label)
		if len(n.Children) > 0 && n.Open {
			k.tree(lines, n.Children, prefix+next)
		}
	}
}
