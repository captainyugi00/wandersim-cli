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
	full := int(math.Round(max(0, min(1, fraction)) * float64(width)))
	return k.s.barFull.Render(strings.Repeat(k.g.Bar.Full, full)) +
		k.s.barEmpty.Render(strings.Repeat(k.g.Bar.Empty, width-full))
}

// Option is one choice in a Select.
type Option struct {
	Label  string
	Detail string
}

// Select is a prompt with a list of options, as in `wandersim init`.
type Select struct {
	Question string
	Hint     string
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
	pad := strings.Repeat(" ", Width(k.g.Select))
	for i, o := range s.Options {
		b.WriteByte('\n')
		label := o.Label
		if o.Detail != "" {
			label += " " + k.g.Separator + " " + o.Detail
		}
		if i == s.Cursor {
			line := k.g.Select + " " + label
			b.WriteString(k.s.selected.Width(max(s.Width, Width(line))).Render(line))
			continue
		}
		b.WriteString(k.s.text.Render(pad + " " + label))
	}
	return b.String()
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
