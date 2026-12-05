package chat

import (
	"context"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// TestWakeRunsOnMail: Wake runs a turn with no user message on the
// letters waiting, a run's report framed as such; with none it calls
// nothing.
func TestWakeRunsOnMail(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "it ended"}, domain.DoneChunk{}}}}
	c, store, _ := newConv(t, p, echoTools{})
	report := domain.Letter{From: domain.Runs, Text: `{"run":"r1"}`}
	c.Events, c.Prompts, c.Inbox = &mailLog{}, mailPrompts, &inbox{batches: [][]domain.Letter{{report}}}
	if _, err := collect(c.Wake(context.Background(), settings())); err != nil {
		t.Fatal(err)
	}
	if len(p.reqs) != 1 {
		t.Fatalf("calls = %d, want 1", len(p.reqs))
	}
	msgs := p.reqs[0].Messages
	if got := msgs[len(msgs)-1]; got.Role != domain.RoleUser || got.Text != `run says: {"run":"r1"}` {
		t.Fatalf("last message = %+v", got)
	}
	if len(store.msgs) != 2 {
		t.Fatalf("transcript = %d messages, want the letter and the answer", len(store.msgs))
	}
	if _, err := collect(c.Wake(context.Background(), settings())); err != nil || len(p.reqs) != 1 {
		t.Fatalf("a wake with no mail must not call the model: %d calls, %v", len(p.reqs), err)
	}
}
