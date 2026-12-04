package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Frame benchmarks: one frame of the shell during a long turn against
// a real model, as on Windows in #200. The transcript holds 200 entries
// of earlier turns, and the live turn has a large open thinking block,
// many tool calls and a markdown answer with code fences, at 200×50.

const (
	frameWidth   = 200
	frameHeight  = 50
	frameEntries = 200
	// frameThinkParas is the live turn's thinking, in paragraphs.
	frameThinkParas = 60
	frameTools      = 40
	// frameOutputLines is the output of each command in the turn;
	// every other tool call is a command (#216).
	frameOutputLines = 20
)

// commandOutput is a command's output: n lines of test results.
func commandOutput(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "ok  \tgithub.com/captainyugi00/wandersim-cli/internal/pkg%d\t0.%02ds\n", i, i)
	}
	return b.String()
}

var thinkingParagraph = "I should look at how the session store keeps its transcript before touching the renderer, " +
	"because the cache lives there and the width changes on resize; the tests pin the golden output, so any " +
	"change in wrapping shows up at once. Next I will read the governor to see where the slots are released.\n\n"

const answerMarkdown = "## Plan\n\nThe store keeps **every** entry; the view renders `bottom-up` and stops once full.\n\n" +
	"1. Read the store\n2. Cache rendered lines\n3. Re-render only the live entry\n\n" +
	"```go\nfunc (c *cached) render(k *kit.Kit, width int) []string {\n\tif c.lines == nil {\n\t\tc.lines = c.entry.Lines(k, width)\n\t}\n\treturn c.lines\n}\n```\n\n" +
	"| step | cost |\n|---|---|\n| wrap | high |\n| paint | high |\n\nThat keeps a frame flat as the turn grows.\n\n"

// longTurnChunks is a realistic turn: thinking, tool calls with
// results, then a markdown answer.
func longTurnChunks(paras, tools int) []domain.Chunk {
	var out []domain.Chunk
	for range paras {
		out = append(out, domain.ThinkingDelta{Text: thinkingParagraph})
	}
	for i := range tools {
		id := domain.ToolCallID(fmt.Sprintf("c%d", i))
		if i%2 == 1 {
			text := commandOutput(frameOutputLines)
			out = append(out,
				domain.ToolCallChunk{Call: domain.ToolCall{ID: id, Name: "shell", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
				domain.ToolResultChunk{Result: domain.ToolResult{CallID: id, Content: text, Output: &domain.CommandOutput{Len: len(text)}}})
			continue
		}
		args := json.RawMessage(fmt.Sprintf(`{"path":"internal/tui/file%d.go","offset":%d}`, i, i*10))
		out = append(out,
			domain.ToolCallChunk{Call: domain.ToolCall{ID: id, Name: "read_file", Args: args}},
			domain.ToolResultChunk{Result: domain.ToolResult{CallID: id, Content: "package tui"}})
	}
	return append(out, words(answerMarkdown)...)
}

// frameModel builds the shell with frameEntries earlier entries and a
// live turn whose chunks are applied; thinking stays the last block
// when answer is false.
func frameModel(b *testing.B, answer bool) *Model {
	b.Helper()
	m := testModel(b, RunnerFunc(func(context.Context, string) iter.Seq2[domain.Chunk, error] {
		return func(func(domain.Chunk, error) bool) {}
	}))
	m.opts.UI.Animations = true
	m.opts.Markdown = testRenderer(b)
	m.showThinking = true
	m.Update(tea.WindowSizeMsg{Width: frameWidth, Height: frameHeight})
	for i := range frameEntries {
		switch i % 4 {
		case 0:
			m.Update(AppendMsg{Entry: &UserEntry{Text: fmt.Sprintf("prompt %d: %s", i, strings.Repeat("refactor the cache ", 6))}})
		case 1:
			e := m.newEntry()
			for _, c := range longTurnChunks(4, 3) {
				e.apply(c, m.opts.now())
			}
			e.finish(stateDone, "")
			m.Update(AppendMsg{Entry: e})
		default:
			m.Update(AppendMsg{Entry: &TextEntry{Text: fmt.Sprintf("answer %d: %s", i, strings.Repeat("words that wrap ", 20))}})
		}
	}
	m.stream(func(ctx context.Context) iter.Seq2[domain.Chunk, error] { return m.opts.Runner.Send(ctx, "") })
	b.Cleanup(func() { m.turn.stop() })
	chunks := longTurnChunks(frameThinkParas, frameTools)
	if !answer {
		// Thinking last, so the working line shows, and tools still run.
		chunks = slices.Concat(longTurnChunks(0, frameTools)[:2*frameTools-1], longTurnChunks(frameThinkParas, 0))
	}
	for _, c := range chunks {
		m.Update(chunkMsg{id: m.turn.id, chunk: c, more: true})
	}
	_ = m.View()
	return m
}

// frameDeltas is how many chunks arrive per frame in the burst case:
// about 240 tokens a second at 30 frames a second.
const frameDeltas = 8

// BenchmarkFrameLongTurn measures one frame of a long turn as Bubble
// Tea runs it, View after every message: an animation tick alone, one
// streamed delta and the tick, or a burst of deltas and the tick. The
// output cases stream the running command's output a line at a time.
func BenchmarkFrameLongTurn(b *testing.B) {
	// Deltas are word-sized and end paragraphs, as a model streams them.
	thinking := thinkingWords(thinkingParagraph)
	text := words("streamed answer text with `code` and **bold** words\n\n")
	// The last command of the thinking-last turn still runs.
	running := domain.ToolCallID(fmt.Sprintf("c%d", frameTools-1))
	var lines []domain.Chunk
	for l := range strings.SplitAfterSeq(commandOutput(frameOutputLines), "\n") {
		if l != "" {
			lines = append(lines, domain.ToolOutputChunk{Call: running, Text: l})
		}
	}
	cases := []struct {
		name   string
		answer bool
		deltas []domain.Chunk
		per    int
	}{
		{name: "tick"},
		{name: "thinking_delta", deltas: thinking, per: 1},
		{name: "thinking_burst", deltas: thinking, per: frameDeltas},
		{name: "text_delta", answer: true, deltas: text, per: 1},
		{name: "text_burst", answer: true, deltas: text, per: frameDeltas},
		{name: "output_delta", deltas: lines, per: 1},
		{name: "output_burst", deltas: lines, per: frameDeltas},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			m := frameModel(b, c.answer)
			clock := testClock
			m.opts.Now = func() time.Time { return clock }
			b.ReportAllocs()
			n := 0
			for b.Loop() {
				for range c.per {
					m.Update(chunkMsg{id: m.turn.id, chunk: c.deltas[n%len(c.deltas)], more: true})
					_ = m.View()
					n++
				}
				// The clock moves a frame per tick, so the working line
				// moves as it would on screen.
				clock = clock.Add(time.Second / time.Duration(m.opts.UI.FPS))
				m.Update(animTick{gen: m.animGen})
				_ = m.View()
			}
		})
	}
}

// thinkingWords splits thinking into word-sized deltas.
func thinkingWords(text string) []domain.Chunk {
	out := words(text)
	for i, c := range out {
		if d, ok := c.(domain.TextDelta); ok {
			out[i] = domain.ThinkingDelta(d)
		}
	}
	return out
}
