// Package kit renders the wandersim.lol terminal motifs: window chrome,
// section labels, prompts, selection lists, trees, chips, bars, buttons,
// receipts and the status bar (docs/brand.md). Every color comes from the
// theme and every character from the glyph set.
package kit

import (
	"charm.land/lipgloss/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

// Kit renders components for one theme and glyph set.
//
// Styling rule: a component styles the plain text it is given. Parameters
// documented as slots (Node.Suffix, Window body, StatusBar center) take
// already-styled strings and are never wrapped again, because an inner
// reset would strip the outer style. Build a new Kit when
// either changes; styles are computed once here, not per frame.
type Kit struct {
	th theme.Theme
	g  glyph.Set
	s  styles
	// marks holds every combination of inline marks, built once.
	marks [markCombos]lipgloss.Style
	// sgr holds the working line's raw style sequences.
	sgr sgr
}

// styles are the precomputed text styles, one per role.
type styles struct {
	text, strong, muted, dim, primary, danger, success, thinking lipgloss.Style
	inverted, selected, chip, chipOutline, card                  lipgloss.Style
	added, removed                                               lipgloss.Style
	keyword, typ, fn, str, number, comment                       lipgloss.Style
	barFull, barEmpty, border, cursor                            lipgloss.Style
}

// New builds a kit. Styles carry exact theme colors; the program's output
// layer downsamples them to the terminal's color profile.
func New(th theme.Theme, g glyph.Set) *Kit {
	c := th.Color
	base := lipgloss.NewStyle()
	k := &Kit{th: th, g: g, s: styles{
		text:        base.Foreground(c(theme.Foreground)),
		strong:      base.Foreground(c(theme.Foreground)).Bold(true),
		muted:       base.Foreground(c(theme.MutedForeground)),
		dim:         base.Foreground(c(theme.Faint)),
		primary:     base.Foreground(c(theme.Primary)),
		danger:      base.Foreground(c(theme.Destructive)),
		success:     base.Foreground(c(theme.Success)),
		thinking:    base.Foreground(c(theme.Thinking)).Italic(true),
		inverted:    base.Foreground(c(theme.PrimaryForeground)).Background(c(theme.Primary)).Bold(true),
		selected:    base.Foreground(c(theme.SelectionForeground)).Background(c(theme.Selection)),
		chip:        base.Foreground(c(theme.PrimaryForeground)).Background(c(theme.Primary)),
		chipOutline: base.Foreground(c(theme.Foreground)).Background(c(theme.Accent)),
		card:        base.Background(c(theme.Card)),
		barFull:     base.Foreground(c(theme.Foreground)),
		barEmpty:    base.Foreground(c(theme.Faint)),
		border:      base.Foreground(c(theme.Border)),
		cursor:      base.Foreground(c(theme.PrimaryForeground)).Background(c(theme.Primary)),
		added:       base.Foreground(c(theme.DiffAdded)),
		removed:     base.Foreground(c(theme.DiffRemoved)),
		keyword:     base.Foreground(c(theme.SyntaxKeyword)).Bold(true),
		typ:         base.Foreground(c(theme.SyntaxType)),
		fn:          base.Foreground(c(theme.SyntaxFunc)),
		str:         base.Foreground(c(theme.SyntaxString)),
		number:      base.Foreground(c(theme.SyntaxNumber)),
		comment:     base.Foreground(c(theme.SyntaxComment)).Italic(true),
	}}
	k.buildMarks()
	k.buildSGR()
	return k
}

// Theme returns the kit's theme.
func (k *Kit) Theme() theme.Theme { return k.th }

// Glyphs returns the kit's glyph set.
func (k *Kit) Glyphs() glyph.Set { return k.g }

// Tone selects a text style by meaning, so callers never pick colors.
type Tone uint8

// Tones.
const (
	ToneText Tone = iota
	ToneStrong
	ToneMuted
	ToneDim
	TonePrimary
	ToneDanger
	ToneSuccess
	ToneThinking
	// ToneAdded and ToneRemoved mark what a diff adds and removes.
	ToneAdded
	ToneRemoved
	// Syntax tones color highlighted code.
	ToneKeyword
	ToneType
	ToneFunc
	ToneString
	ToneNumber
	ToneComment
)

// Paint renders s in the given tone.
func (k *Kit) Paint(t Tone, s string) string { return k.tone(t).Render(s) }

func (k *Kit) tone(t Tone) lipgloss.Style {
	switch t {
	case ToneStrong:
		return k.s.strong
	case ToneMuted:
		return k.s.muted
	case ToneDim:
		return k.s.dim
	case TonePrimary:
		return k.s.primary
	case ToneDanger:
		return k.s.danger
	case ToneSuccess:
		return k.s.success
	case ToneAdded:
		return k.s.added
	case ToneRemoved:
		return k.s.removed
	case ToneThinking:
		return k.s.thinking
	case ToneKeyword:
		return k.s.keyword
	case ToneType:
		return k.s.typ
	case ToneFunc:
		return k.s.fn
	case ToneString:
		return k.s.str
	case ToneNumber:
		return k.s.number
	case ToneComment:
		return k.s.comment
	default:
		return k.s.text
	}
}

// Color returns a theme color for callers that animate between tokens.
func (k *Kit) Color(t theme.Token) theme.Color { return k.th.Color(t) }

// Width is the display width of s, ignoring ANSI sequences.
func Width(s string) int { return lipgloss.Width(s) }
