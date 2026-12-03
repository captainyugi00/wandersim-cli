package resilience

import (
	"slices"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// channel is one stream of deltas, answer text or reasoning: what has
// been shown, and the guard that trims repeats after a resume.
type channel struct {
	sent  strings.Builder
	guard overlapGuard
	wrap  func(string) domain.Chunk
}

// turn is what one Stream call has delivered so far, across attempts.
type turn struct {
	cfg   config.Retry
	yield func(domain.Chunk, error) bool

	text, thinking channel
	calls          int
	// dropThinking: a resumed answer continues its text; fresh reasoning
	// from the new attempt would be out of place.
	dropThinking bool
	// resumed is the attempt whose Resumed notice is still to be sent.
	resumed int
}

func newTurn(cfg config.Retry, yield func(domain.Chunk, error) bool) *turn {
	t := &turn{cfg: cfg, yield: yield}
	t.text.wrap = func(s string) domain.Chunk { return domain.TextDelta{Text: s} }
	t.thinking.wrap = func(s string) domain.Chunk { return domain.ThinkingDelta{Text: s} }
	return t
}

// admit forwards one upstream chunk, de-duplicating resumed text. It
// returns false once the consumer stops.
func (t *turn) admit(c domain.Chunk) bool {
	switch d := c.(type) {
	case domain.TextDelta:
		return t.delta(c, d.Text, &t.text, &t.thinking)
	case domain.ThinkingDelta:
		if t.dropThinking {
			return true
		}
		return t.delta(c, d.Text, &t.thinking, &t.text)
	case domain.ToolCallChunk:
		t.calls++
	}
	return t.flush() && t.send(c)
}

// delta forwards one delta on own. The other channel's held text is
// released first, since that channel has moved on. An unguarded delta
// goes out as the very chunk received, with no copy: the hot path.
func (t *turn) delta(c domain.Chunk, s string, own, other *channel) bool {
	if !t.release(other) {
		return false
	}
	if !own.guard.armed {
		own.sent.WriteString(s)
		return t.send(c)
	}
	if s = own.guard.feed(s); s == "" {
		return true
	}
	own.sent.WriteString(s)
	return t.send(own.wrap(s))
}

// flush releases text either guard still holds.
func (t *turn) flush() bool { return t.release(&t.thinking) && t.release(&t.text) }

func (t *turn) release(ch *channel) bool {
	s := ch.guard.flush()
	if s == "" {
		return true
	}
	ch.sent.WriteString(s)
	return t.send(ch.wrap(s))
}

// send yields c, preceded by the Resumed notice when this is the first
// content of a resumed attempt.
func (t *turn) send(c domain.Chunk) bool {
	if t.resumed > 0 {
		notice := domain.Resumed{Attempt: t.resumed, Overlap: t.text.guard.dropped + t.thinking.guard.dropped}
		t.resumed = 0
		if !t.yield(notice, nil) {
			return false
		}
	}
	return t.yield(c, nil)
}

// resume prepares attempt's request. With answer text already shown,
// the request ends with that partial answer, so the provider continues
// it; otherwise the call restarts and repeated reasoning is trimmed.
func (t *turn) resume(orig domain.Request, attempt int) domain.Request {
	t.resumed = attempt
	t.text.guard.dropped, t.thinking.guard.dropped = 0, 0
	if t.text.sent.Len() == 0 {
		t.thinking.guard.arm(t.thinking.sent.String(), t.cfg.OverlapWindow, t.cfg.MinOverlap)
		return orig
	}
	t.dropThinking = true
	t.text.guard.arm(t.text.sent.String(), t.cfg.OverlapWindow, t.cfg.MinOverlap)
	req := orig
	req.Messages = append(slices.Clip(orig.Messages), domain.Message{
		Role: domain.RoleAssistant, Text: t.text.sent.String(), Thinking: t.thinking.sent.String(),
	})
	return req
}
