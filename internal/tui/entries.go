package tui

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// UserEntry is a submitted prompt, shown after the prompt glyph.
type UserEntry struct{ Text string }

// Lines implements Entry.
func (u *UserEntry) Lines(k *kit.Kit, width int) []string {
	g := k.Glyphs()
	prefix := k.Paint(kit.ToneMuted, g.Cursor) + " "
	return wrap(k, u.Text, width, kit.ToneStrong, prefix, spaces(kit.Width(prefix)))
}

// Version implements Entry; a prompt never changes.
func (u *UserEntry) Version() uint64 { return 0 }

// NoticeEntry is a one-off line from the shell itself.
type NoticeEntry struct {
	Text string
	Tone kit.Tone
}

// Lines implements Entry.
func (n *NoticeEntry) Lines(k *kit.Kit, width int) []string {
	return wrap(k, n.Text, width, n.Tone, "", "")
}

// Version implements Entry.
func (n *NoticeEntry) Version() uint64 { return 0 }

// TextEntry is plain assistant text. Streaming answers (#20) replace it
// with a live entry.
type TextEntry struct{ Text string }

// Lines implements Entry.
func (e *TextEntry) Lines(k *kit.Kit, width int) []string {
	return wrap(k, e.Text, width, kit.ToneText, "", "")
}

// Version implements Entry.
func (e *TextEntry) Version() uint64 { return 0 }

func spaces(n int) string { return strings.Repeat(" ", n) }
