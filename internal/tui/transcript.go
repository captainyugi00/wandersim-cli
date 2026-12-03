package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// Entry is one block of the transcript. Lines is called only when the
// entry's Version or the width changes; the result is cached.
type Entry interface {
	Lines(k *kit.Kit, width int) []string
	Version() uint64
}

// cached keeps an entry's lines until its version, the width or the kit
// (a theme change) moves on.
type cached struct {
	entry   Entry
	kit     *kit.Kit
	width   int
	version uint64
	lines   []string
}

func (c *cached) render(k *kit.Kit, width int) []string {
	if v := c.entry.Version(); c.lines == nil || c.kit != k || c.width != width || c.version != v {
		c.lines, c.kit, c.width, c.version = c.entry.Lines(k, width), k, width, v
	}
	return c.lines
}

// Transcript is the scrolling conversation. It renders bottom-up and
// stops once the screen is full, so a frame costs the same with ten
// entries or ten thousand.
type Transcript struct {
	items []cached
	// offset is how many lines the view is scrolled up from the bottom;
	// zero follows new output.
	offset int
}

// gap is the blank rows between entries.
const gap = 1

// Append adds an entry at the bottom.
func (t *Transcript) Append(e Entry) { t.items = append(t.items, cached{entry: e}) }

// Len is the number of entries.
func (t *Transcript) Len() int { return len(t.items) }

// Clear removes every entry.
func (t *Transcript) Clear() { t.items, t.offset = nil, 0 }

// Following reports whether the view tracks the newest output.
func (t *Transcript) Following() bool { return t.offset == 0 }

// Scroll moves the view by delta lines (positive is up, into history),
// clamped to the content.
func (t *Transcript) Scroll(k *kit.Kit, width, height, delta int) {
	t.offset = max(0, t.offset+delta)
	if delta > 0 {
		// Only count as far as needed to clamp.
		if total := t.count(k, width, t.offset+height); total < t.offset+height {
			t.offset = max(0, total-height)
		}
	}
}

// Each calls fn for every entry, oldest first.
func (t *Transcript) Each(fn func(Entry)) {
	for i := range t.items {
		fn(t.items[i].entry)
	}
}

// Hit maps a row of the transcript window (0 is the top) to the entry
// under it and the line within that entry.
func (t *Transcript) Hit(k *kit.Kit, width, height, row int) (Entry, int, bool) {
	// Rows count up from the bottom of the window.
	fromBottom := height - 1 - row + t.offset
	if row < 0 || row >= height {
		return nil, 0, false
	}
	n := 0
	for i := len(t.items) - 1; i >= 0; i-- {
		block := t.items[i].render(k, width)
		if fromBottom < n+len(block) {
			return t.items[i].entry, len(block) - 1 - (fromBottom - n), true
		}
		n += len(block)
		if i > 0 {
			if fromBottom < n+gap {
				return nil, 0, false
			}
			n += gap
		}
	}
	return nil, 0, false
}

// Bottom returns to following new output.
func (t *Transcript) Bottom() { t.offset = 0 }

// Top scrolls to the first line.
func (t *Transcript) Top(k *kit.Kit, width, height int) {
	t.offset = max(0, t.count(k, width, -1)-height)
}

// count totals rendered lines, stopping once limit is reached (limit < 0
// counts everything).
func (t *Transcript) count(k *kit.Kit, width, limit int) int {
	n := 0
	for i := len(t.items) - 1; i >= 0; i-- {
		n += len(t.items[i].render(k, width))
		if i > 0 {
			n += gap
		}
		if limit >= 0 && n >= limit {
			return n
		}
	}
	return n
}

// View returns exactly height lines: the window offset lines up from the
// bottom, top-padded with blanks when the content is short. below is how
// many lines are hidden under the window.
func (t *Transcript) View(k *kit.Kit, width, height int) (lines []string, below int) {
	need := height + t.offset
	var rev []string // lines from the bottom up
	for i := len(t.items) - 1; i >= 0 && len(rev) < need; i-- {
		block := t.items[i].render(k, width)
		for j := len(block) - 1; j >= 0 && len(rev) < need; j-- {
			rev = append(rev, block[j])
		}
		if i > 0 && len(rev) < need {
			rev = append(rev, "")
		}
	}
	skip := min(t.offset, len(rev))
	rev = rev[skip:]
	out := make([]string, height)
	for i := range min(height, len(rev)) {
		out[height-1-i] = rev[i]
	}
	return out, skip
}

// wrap word-wraps plain text to width and paints each line in tone,
// with prefix on the first line and indent on the rest.
func wrap(k *kit.Kit, text string, width int, tone kit.Tone, prefix, indent string) []string {
	wrapped := strings.Split(wrapPlain(text, max(1, width-kit.Width(prefix))), "\n")
	out := make([]string, len(wrapped))
	for i, l := range wrapped {
		lead := indent
		if i == 0 {
			lead = prefix
		}
		out[i] = lead + k.Paint(tone, l)
	}
	return out
}

// wrapPlain word-wraps unstyled text to width cells.
func wrapPlain(text string, width int) string { return ansi.Wrap(text, width, "") }
