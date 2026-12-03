package kit

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Section renders a "// label" heading.
func (k *Kit) Section(label string) string {
	return k.s.muted.Render(k.g.Section + " " + label)
}

// Prompt renders "$ command" with a dim dollar sign.
func (k *Kit) Prompt(command string) string {
	return k.s.muted.Render(k.g.Prompt) + " " + k.s.strong.Render(command)
}

// Caret renders the block caret, or a blank of equal width when off.
func (k *Kit) Caret(on bool) string {
	if !on {
		return strings.Repeat(" ", Width(k.g.Caret))
	}
	return k.s.primary.Render(k.g.Caret)
}

// CaretOver renders the cell under a text caret: the character inverted
// while the caret is on, plain while it is off. Pass a space at the end
// of the input.
func (k *Kit) CaretOver(ch string, on bool) string {
	if on {
		return k.s.cursor.Render(ch)
	}
	return k.s.text.Render(ch)
}

// Wordmark renders "> name▮" as in the site header.
func (k *Kit) Wordmark(name string, caretOn bool) string {
	return k.s.muted.Render(k.g.Cursor) + " " + k.s.strong.Render(name) + k.Caret(caretOn)
}

// Bullets renders a "+ item" list.
func (k *Kit) Bullets(items ...string) string {
	lines := make([]string, len(items))
	for i, it := range items {
		lines[i] = k.s.muted.Render(k.g.Bullet) + " " + k.s.text.Render(it)
	}
	return strings.Join(lines, "\n")
}

// Rule renders a dashed horizontal rule of the given width.
func (k *Kit) Rule(width int) string {
	return k.s.dim.Render(strings.Repeat(k.g.Rule, max(width, 0)))
}

// Join joins parts with the separator glyph: "22 models · 10 abliterated".
//
// Every part is styled with tone, so the result can fill a slot without
// any segment falling back to the terminal's default color.
func (k *Kit) Join(t Tone, parts ...string) string {
	style := k.tone(t)
	styled := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			styled = append(styled, style.Render(p))
		}
	}
	return strings.Join(styled, style.Render(" ")+k.s.muted.Render(k.g.Separator)+style.Render(" "))
}

// Wrap word-wraps plain text to width cells and paints each line in
// tone, with prefix on the first line and indent on the rest. The
// prefix and indent come styled and count toward the width.
func (k *Kit) Wrap(text string, width int, t Tone, prefix, indent string) []string {
	wrapped := strings.Split(ansi.Wrap(text, max(1, width-Width(prefix)), ""), "\n")
	out := make([]string, len(wrapped))
	for i, l := range wrapped {
		lead := indent
		if i == 0 {
			lead = prefix
		}
		out[i] = lead + k.Paint(t, l)
	}
	return out
}

// Truncate shortens s to width display cells, ending with the ellipsis glyph.
func (k *Kit) Truncate(s string, width int) string {
	if Width(s) <= width {
		return s
	}
	ell := Width(k.g.Ellipsis)
	if width <= ell {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(width-ell).Render(s) + k.g.Ellipsis
}
