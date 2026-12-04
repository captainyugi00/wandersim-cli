package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/mailbox"
)

// mailTokenDelay keeps a step agent's turn long enough to write to it.
const mailTokenDelay = 2 * time.Millisecond

// TestUserJoinsAStepAgent writes to a running step agent: the letter
// joins its turn, is recorded in its transcript, the agent answers, and
// its mailbox is freed when the step ends.
func TestUserJoinsAStepAgent(t *testing.T) {
	cfg := config.Defaults()
	cfg.Mock.TokenDelay = config.Duration(mailTokenDelay)
	r := newSwarmRig(t, cfg, false)
	sub, err := r.rt.events.Subscribe(eventBuffer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	type outcome struct{ err error }
	done := make(chan outcome, 1)
	go func() {
		_, err := r.sw.executor("main-session", "", nil).Run(context.Background(), r.plan(t, "fix the parser", 1))
		done <- outcome{err}
	}()

	// The first step's agent, from the plan the executor announces.
	var agent domain.AgentID
	for agent == "" {
		if p, ok := (<-sub.C()).(domain.PlanReady); ok {
			agent = p.Layers[0].Steps[0].Agent
		}
	}
	// Its mailbox opens when it spawns; write as soon as it does.
	for {
		err := r.rt.mail.Post(domain.You, agent, "please keep it short")
		if err == nil {
			break
		}
		if !errors.Is(err, mailbox.ErrNoMailbox) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}

	var delivered *domain.MailDelivered
	streamedAfter := false
	for delivered == nil || !streamedAfter {
		switch e := (<-sub.C()).(type) {
		case domain.MailDelivered:
			delivered = &e
		case domain.AgentStreamed:
			if delivered != nil && e.Agent == agent {
				streamedAfter = true
			}
		}
	}
	if delivered.Agent != agent || delivered.From != domain.You || delivered.Text != "please keep it short" {
		t.Fatalf("delivered %+v", delivered)
	}
	if res := <-done; res.err != nil {
		t.Fatal(res.err)
	}
	if n := r.rt.mail.Len(); n != 0 {
		t.Fatalf("%d mailboxes outlived their agents", n)
	}
	sessions, err := r.sw.store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, s := range sessions {
		_, msgs, err := r.sw.store.Load(context.Background(), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if m.Role == domain.RoleUser && strings.Contains(m.Text, "please keep it short") {
				found++
			}
		}
	}
	if found != 1 {
		t.Fatal("the letter is not in the agent's transcript")
	}
}
