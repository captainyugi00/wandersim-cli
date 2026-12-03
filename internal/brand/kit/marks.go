package kit

import (
	"charm.land/lipgloss/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// Mark is an inline text style of rendered markdown. Marks combine: a
// bold link inside a heading is MarkHeading|MarkStrong|MarkLink.
type Mark uint8

// Marks.
const (
	MarkStrong Mark = 1 << iota
	MarkEmphasis
	MarkCode
	MarkLink
	MarkStrike
	MarkMuted
	MarkHeading
	// markEnd is one past the last mark bit.
	markEnd
)

// markCombos is how many mark combinations there are.
const markCombos = int(markEnd)

// Marked renders s with the marks m. Plain text (no marks) renders in
// the text tone.
func (k *Kit) Marked(m Mark, s string) string { return k.marks[m&(markEnd-1)].Render(s) }

// buildMarks computes every mark combination once. Foreground priority:
// code, link, heading, muted, strike, then the text color.
func (k *Kit) buildMarks() {
	c := k.th.Color
	for i := range k.marks {
		m := Mark(i)
		st := lipgloss.NewStyle()
		switch {
		case m&MarkCode != 0:
			st = st.Foreground(c(theme.Foreground)).Background(c(theme.Accent))
		case m&MarkLink != 0:
			st = st.Foreground(c(theme.Link)).Underline(true)
		case m&MarkHeading != 0:
			st = st.Foreground(c(theme.Primary))
		case m&MarkMuted != 0:
			st = st.Foreground(c(theme.MutedForeground))
		case m&MarkStrike != 0:
			st = st.Foreground(c(theme.Faint))
		default:
			st = st.Foreground(c(theme.Foreground))
		}
		if m&(MarkStrong|MarkHeading) != 0 {
			st = st.Bold(true)
		}
		if m&MarkEmphasis != 0 {
			st = st.Italic(true)
		}
		if m&MarkStrike != 0 {
			st = st.Strikethrough(true)
		}
		k.marks[i] = st
	}
}
