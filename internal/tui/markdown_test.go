package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/markdown"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

const markdownAnswer = "Here is the **plan**:\n\n1. **Survey**: map the packages\n2. **Edit**: run `go test`\n\n```go\nfunc (s *Session) Close() {\n\ts.cancel()\n}\n```\nDone."

func testRenderer(tb testing.TB) *markdown.Renderer {
	tb.Helper()
	lx, err := markdown.LoadLexicon(assets.FS())
	if err != nil {
		tb.Fatal(err)
	}
	return markdown.New(lx, config.Defaults().UI.TabWidth)
}

// words splits text into word-sized tokens, as a model streams them.
func words(text string) []domain.Chunk {
	var out []domain.Chunk
	for rest := text; rest != ""; {
		i := strings.IndexAny(rest[1:], " \n")
		if i < 0 {
			out = append(out, domain.TextDelta{Text: rest})
			break
		}
		out = append(out, domain.TextDelta{Text: rest[:i+1]})
		rest = rest[i+1:]
	}
	return out
}

func TestMarkdownAnswerGolden(t *testing.T) {
	m := testModel(t, &script{chunks: append(words(markdownAnswer), domain.DoneChunk{})})
	m.opts.Markdown = testRenderer(t)
	submit(m, "plan it")
	golden.Assert(t, "answer_markdown", screen(m))
}

// TestMarkdownStreamsCleanly renders the entry after every byte: no
// frame overflows the width or shows raw emphasis or fence markers.
func TestMarkdownStreamsCleanly(t *testing.T) {
	text, shown := Text{}, false
	e := newLiveEntry(&text, &shown)
	e.render = testRenderer(t)
	k := testKit(t)
	for i := range len(markdownAnswer) {
		e.apply(domain.TextDelta{Text: markdownAnswer[i : i+1]}, time.Time{})
		for _, l := range e.Lines(k, testWidth) {
			plain := ansi.Strip(l)
			if kit.Width(l) > testWidth || strings.Contains(plain, "**") || strings.Contains(plain, "```") {
				t.Fatalf("after %q: bad line %q", markdownAnswer[:i+1], plain)
			}
		}
	}
	if got := e.answer(); got != markdownAnswer {
		t.Fatalf("answer = %q", got)
	}
}
