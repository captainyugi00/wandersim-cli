package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// inbox hands out one batch of letters per Take.
type inbox struct{ batches [][]domain.Letter }

func (b *inbox) Take() []domain.Letter {
	if len(b.batches) == 0 {
		return nil
	}
	out := b.batches[0]
	b.batches = b.batches[1:]
	return out
}

// mailLog records MailDelivered events.
type mailLog struct{ got []domain.MailDelivered }

func (l *mailLog) Publish(e domain.Event) int {
	if m, ok := e.(domain.MailDelivered); ok {
		l.got = append(l.got, m)
	}
	return 1
}

var mailPrompts = Prompts{MailUser: "user says: %s", MailPeer: "%s says: %s", MailRun: "run says: %s"}

func TestMailJoinsTheTurn(t *testing.T) {
	user := domain.Letter{From: domain.You, Text: "use tabs"}
	peer := domain.Letter{From: "run/s2", Text: "api is ready"}
	tests := []struct {
		name    string
		batches [][]domain.Letter
		scripts [][]domain.Chunk
		// calls is how many model calls the turn makes; last is the
		// last request's final message text.
		calls int
		last  string
	}{
		{
			name:    "waiting before the first call",
			batches: [][]domain.Letter{{user}},
			scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}},
			calls:   1, last: "user says: use tabs",
		},
		{
			name:    "arrives during the answer: the turn goes on",
			batches: [][]domain.Letter{nil, {peer}},
			scripts: [][]domain.Chunk{
				{domain.TextDelta{Text: "first"}, domain.DoneChunk{}},
				{domain.TextDelta{Text: "noted"}, domain.DoneChunk{}},
			},
			calls: 2, last: "run/s2 says: api is ready",
		},
		{
			name:    "arrives during a tool call",
			batches: [][]domain.Letter{nil, {user}},
			scripts: [][]domain.Chunk{
				{
					domain.ToolCallChunk{Call: domain.ToolCall{ID: "c1", Name: "read_file"}},
					domain.DoneChunk{Reason: domain.StopToolUse},
				},
				{domain.TextDelta{Text: "done"}, domain.DoneChunk{}},
			},
			calls: 2, last: "user says: use tabs",
		},
		{
			name:    "no mail",
			scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}},
			calls:   1, last: "task",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &scripted{scripts: tt.scripts}
			c, store, _ := newConv(t, p, echoTools{})
			log := &mailLog{}
			c.Events, c.Prompts, c.Inbox = log, mailPrompts, &inbox{batches: tt.batches}
			if _, err := collect(c.Send(context.Background(), settings(), "task")); err != nil {
				t.Fatal(err)
			}
			if len(p.reqs) != tt.calls {
				t.Fatalf("calls = %d, want %d", len(p.reqs), tt.calls)
			}
			msgs := p.reqs[len(p.reqs)-1].Messages
			if got := msgs[len(msgs)-1]; got.Role != domain.RoleUser || got.Text != tt.last {
				t.Fatalf("last message = %+v, want user %q", got, tt.last)
			}
			delivered := 0
			for _, b := range tt.batches {
				delivered += len(b)
			}
			if len(log.got) != delivered {
				t.Fatalf("MailDelivered = %v, want %d", log.got, delivered)
			}
			recorded := 0
			for _, m := range store.msgs {
				if m.Role == domain.RoleUser && strings.Contains(m.Text, " says: ") {
					recorded++
				}
			}
			if recorded != delivered {
				t.Fatalf("transcript has %d letters, want %d", recorded, delivered)
			}
		})
	}
}

func TestMailDeliveredNamesSenderAndRecipient(t *testing.T) {
	p := &scripted{scripts: [][]domain.Chunk{{domain.TextDelta{Text: "ok"}, domain.DoneChunk{}}}}
	c, _, _ := newConv(t, p, nil)
	log := &mailLog{}
	c.Events, c.Prompts = log, mailPrompts
	c.Inbox = &inbox{batches: [][]domain.Letter{{{From: domain.You, Text: "hi"}}}}
	if _, err := collect(c.Send(context.Background(), settings(), "task")); err != nil {
		t.Fatal(err)
	}
	if len(log.got) != 1 || log.got[0].Agent != "main" || log.got[0].From != domain.You || log.got[0].Text != "hi" {
		t.Fatalf("got %+v", log.got)
	}
}
