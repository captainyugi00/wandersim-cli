package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestLineWrapMatchesFullWrap(t *testing.T) {
	k := testKit(t)
	gutter := k.Paint(kit.ToneDim, k.Glyphs().Box.Vertical) + " "
	texts := map[string]string{
		"paragraphs": strings.Repeat(thinkingParagraph, 2),
		"crlf":       "first line\r\nsecond line\r\n\r\nthird",
		"trailing":   "spaces at the end   \n  and at the start\n\n\n",
		"long word":  strings.Repeat("x", 150) + " short\n" + strings.Repeat("y", 90),
		"wide":       strings.Repeat("日本語のテキスト、折り返し。", 8) + "\n" + strings.Repeat("🙂 ", 30),
		"tabs":       "a\tb\tc\n\td",
		"empty":      "",
	}
	for name, text := range texts {
		for _, width := range []int{1, 7, 40} {
			for _, step := range []int{3, 23} {
				var w lineWrap
				for end := 0; end <= len(text); end = min(len(text)+1, end+step) {
					// Grow by bytes, as a stream would, but only on rune boundaries.
					cut := text[:end]
					for !strings.HasPrefix(text, cut) || !validCut(text, end) {
						end++
						cut = text[:end]
					}
					got := w.wrap(k, cut, width, kit.ToneThinking, gutter)
					want := k.Wrap(cut, width, kit.ToneThinking, gutter, gutter)
					if !slices.Equal(got, want) {
						t.Fatalf("%s at width %d, %d bytes: incremental wrap differs\n got %q\nwant %q", name, width, end, got, want)
					}
					if end == len(text) {
						break
					}
				}
			}
		}
	}
}

// validCut reports whether text can be cut at i without splitting a rune.
func validCut(text string, i int) bool {
	return i >= len(text) || i == 0 || (text[i]&0xC0) != 0x80
}

// liveChunks is a turn whose thinking and answer arrive word by word.
func liveChunks() []domain.Chunk {
	return slices.Concat(thinkingWords(strings.Repeat(thinkingParagraph, 2)), longTurnChunks(0, 3),
		words(answerMarkdown), thinkingWords(thinkingParagraph), []domain.Chunk{domain.ToolCallChunk{Call: toolCall}})
}

func TestCachedLiveEntryRendersLikeAFreshOne(t *testing.T) {
	m := testModel(t, nil)
	m.opts.Markdown = testRenderer(t)
	k := testKit(t)
	const width = 70
	now := time.Unix(0, 0)
	for _, open := range []bool{true, false} {
		m.showThinking = open
		streamed := m.newEntry()
		for i, c := range liveChunks() {
			streamed.apply(c, now)
			if i%3 == 0 {
				streamed.tick(now.Add(time.Second), m.opts.UI.RiseDuration.Std())
			}
			streamed.Lines(k, width)
		}
		fresh := m.newEntry()
		for _, c := range liveChunks() {
			fresh.apply(c, now)
		}
		fresh.frame = streamed.frame
		fresh.rising = streamed.rising
		if got, want := streamed.Lines(k, width), fresh.Lines(k, width); !slices.Equal(got, want) {
			t.Fatalf("open=%v: streamed entry renders differently\n got %q\nwant %q", open, got, want)
		}
		// A resize and a fold re-render from scratch, still the same.
		streamed.Click(streamed.headers[0])
		fresh.Click(fresh.headers[0])
		if got, want := streamed.Lines(k, width-9), fresh.Lines(k, width-9); !slices.Equal(got, want) {
			t.Fatalf("open=%v: resized and folded entry renders differently", open)
		}
	}
}

func TestTicksReuseUnchangedBlocks(t *testing.T) {
	m := testModel(t, nil)
	m.opts.Markdown = testRenderer(t)
	m.showThinking = true
	k := testKit(t)
	e := m.newEntry()
	now := time.Unix(0, 0)
	for _, c := range liveChunks() {
		e.apply(c, now)
	}
	e.Lines(k, 80)
	think := &e.blocks[0].cache.lines[0]
	e.tick(now.Add(time.Second), m.opts.UI.RiseDuration.Std())
	e.Lines(k, 80)
	if &e.blocks[0].cache.lines[0] != think {
		t.Fatal("a tick re-rendered the thinking it did not change")
	}

	e.finish(stateInterrupted, "")
	v := e.Version()
	e.tick(now.Add(2*time.Second), m.opts.UI.RiseDuration.Std())
	if e.Version() != v {
		t.Fatal("a tick that moves nothing must not redraw the entry")
	}
}

// pullAll feeds the running turn's chunks into m, one Update each, as
// Bubble Tea would, without running the ticks.
func pullAll(m *Model) {
	for m.turn != nil {
		m.Update(m.turn.pull()())
	}
}

func TestChunksCoalesceIntoFrames(t *testing.T) {
	m := testModel(t, fullTurn())
	m.opts.UI.Animations = true
	m.startTurn("fix the bug")
	if !m.ticking {
		t.Fatal("a turn starts the ticks")
	}
	entry := m.turn.entry
	for range 3 {
		m.Update(m.turn.pull()())
	}
	if len(entry.blocks) != 0 || len(m.turn.pending) != 3 {
		t.Fatalf("chunks wait for the frame: %d blocks, %d pending", len(entry.blocks), len(m.turn.pending))
	}
	v := entry.Version()
	m.Update(animTick{gen: m.animGen})
	if len(m.turn.pending) != 0 || len(entry.blocks) != 2 {
		t.Fatalf("a tick applies the frame's chunks: %d blocks, %d pending", len(entry.blocks), len(m.turn.pending))
	}
	if entry.Version() == v {
		t.Fatal("and redraws the entry")
	}
	m.Update(m.turn.pull()())
	m.Update(keyMsg("x"))
	if len(m.turn.pending) != 0 {
		t.Fatal("any other message applies held chunks first")
	}
	pullAll(m)

	// The end of the turn applies what was held: the same screen as a
	// shell without animations, which applies each chunk at once.
	plain := testModel(t, fullTurn())
	plain.Update(keyMsg("x"))
	drive(plain, plain.startTurn("fix the bug"))
	if got, want := screen(m), screen(plain); got != want {
		t.Fatalf("coalesced turn differs:\n%s\nwant:\n%s", got, want)
	}
}

func TestChunksApplyAtOnceWithoutTicks(t *testing.T) {
	m := testModel(t, fullTurn())
	m.startTurn("fix the bug")
	m.Update(m.turn.pull()())
	if len(m.turn.pending) != 0 || len(m.turn.entry.blocks) != 1 {
		t.Fatal("without ticks a chunk shows at once")
	}
	pullAll(m)
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: testWidth, Height: testHeight}); cmd != nil {
		t.Fatal("nothing left to do")
	}
}
