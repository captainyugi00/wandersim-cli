package tui

import (
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// replay rebuilds the transcript from stored messages. Assistant turns
// replay through the same live entry that streamed them, so a resumed
// session looks as it did.
func (m *Model) replay(msgs []domain.Message) {
	m.transcript.Clear()
	// A resumed session is under way: the welcome hero goes with the
	// old transcript.
	m.hero = nil
	var live *LiveEntry
	end := func() {
		if live != nil {
			live.finish(stateDone, "")
			live = nil
		}
	}
	turn := func() *LiveEntry {
		if live == nil {
			live = m.newEntry()
			m.transcript.Append(live)
		}
		return live
	}
	for _, msg := range msgs {
		switch {
		case msg.Mark == domain.MarkClear:
			end()
			m.transcript.Append(&NoticeEntry{Text: m.opts.Text.HistoryCleared, Tone: kit.ToneMuted})
		case msg.Mark == domain.MarkCompact:
			end()
			m.transcript.Append(&NoticeEntry{Text: m.opts.Text.HistoryCompacted, Tone: kit.ToneMuted})
		case msg.Mark == domain.MarkRewind:
			end()
			m.transcript.Append(&NoticeEntry{Text: m.opts.Text.HistoryRewound, Tone: kit.ToneMuted})
		case msg.Role == domain.RoleUser:
			end()
			m.transcript.Append(&UserEntry{Text: msg.Text})
		case msg.Role == domain.RoleAssistant:
			e := turn()
			for _, c := range assistantChunks(msg) {
				e.apply(c, time.Time{})
			}
		case msg.Role == domain.RoleTool && msg.ToolResult != nil:
			turn().apply(domain.ToolResultChunk{Result: *msg.ToolResult}, time.Time{})
		}
	}
	end()
	m.transcript.Bottom()
}

// assistantChunks is a stored assistant message as the chunks that
// built it.
func assistantChunks(msg domain.Message) []domain.Chunk {
	var out []domain.Chunk
	if msg.Thinking != "" {
		out = append(out, domain.ThinkingDelta{Text: msg.Thinking})
	}
	if msg.Text != "" {
		out = append(out, domain.TextDelta{Text: msg.Text})
	}
	for _, c := range msg.ToolCalls {
		out = append(out, domain.ToolCallChunk{Call: c})
	}
	return out
}
