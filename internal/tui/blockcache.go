package tui

import (
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

// A live turn re-renders on every animation tick and every streamed
// chunk, while its thinking, answer and tool cards rarely change. The
// caches here keep each block's lines so a frame renders only what
// moved (#200). They are filled from Lines, which the transcript calls
// only when the entry's version changed: a memo of pure functions of
// the block, keyed by everything the lines depend on, so View stays
// pure by contract.

// blockKey is what a block's lines depend on besides the kit and the
// width: its revision, the spinner frame for a running tool card, and
// the fold for thinking.
type blockKey struct {
	rev   uint64
	frame int
	open  bool
}

// blockLines keeps a block's rendered lines until the kit, the width
// or the key changes.
type blockLines struct {
	kit   *kit.Kit
	width int
	key   blockKey
	lines []string
}

// get returns the cached lines, rendering them with fn when stale.
func (c *blockLines) get(k *kit.Kit, width int, key blockKey, fn func() []string) []string {
	if c.lines == nil || c.kit != k || c.width != width || c.key != key {
		c.lines, c.kit, c.width, c.key = fn(), k, width, key
	}
	return c.lines
}

// lineWrap wraps text that only grows, such as streaming thinking.
// Wrapping is per hard line, so the lines before the last newline are
// settled: each is wrapped and painted once, and a delta re-wraps only
// the open line after it.
type lineWrap struct {
	kit   *kit.Kit
	width int
	// done is how many bytes of the text are settled, just past a
	// newline; lines are their wrapped rows.
	done  int
	lines []string
}

// wrap word-wraps text like kit.Wrap with the same prefix on every
// row, reusing the settled rows.
func (w *lineWrap) wrap(k *kit.Kit, text string, width int, tone kit.Tone, prefix string) []string {
	if w.kit != k || w.width != width || w.done > len(text) {
		*w = lineWrap{kit: k, width: width}
	}
	if i := strings.LastIndexByte(text[w.done:], '\n'); i >= 0 {
		w.lines = append(w.lines, k.Wrap(text[w.done:w.done+i], width, tone, prefix, prefix)...)
		w.done += i + 1
	}
	tail := k.Wrap(text[w.done:], width, tone, prefix, prefix)
	out := make([]string, 0, len(w.lines)+len(tail))
	return append(append(out, w.lines...), tail...)
}
