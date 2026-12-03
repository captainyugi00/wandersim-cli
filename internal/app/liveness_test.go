package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
)

// Liveness timings for the wired-stack test: short so it runs fast.
const (
	liveSweep  = time.Millisecond
	liveStale  = 150 * time.Millisecond
	liveReap   = 100 * time.Millisecond
	liveWait   = 5 * time.Second
	liveChatty = 2 * time.Millisecond
)

// On the wired stack, an agent that publishes events stays live while a
// silent one is marked stale and then reaped, and nothing leaks after.
func TestStackReapsHungAgents(t *testing.T) {
	cfg := config.Defaults()
	cfg.Liveness = config.Liveness{
		Sweep: config.Duration(liveSweep), StaleAfter: config.Duration(liveStale), ReapAfter: config.Duration(liveReap),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt, err := newStack(ctx, cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	sub, err := rt.events.Subscribe(cfg.Bus.SubscriberBuffer, func(e domain.Event) bool {
		_, ok := e.(domain.AgentLivenessChanged)
		return ok
	})
	if err != nil {
		t.Fatal(err)
	}
	const sid = domain.SessionID("s")
	hungCtx, _, err := rt.live.Register(ctx, sid, "hung")
	if err != nil {
		t.Fatal(err)
	}
	chattyCtx, chatty, err := rt.live.Register(ctx, sid, "chatty")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { <-hungCtx.Done() })
	stop := make(chan struct{})
	wg.Go(func() {
		tick := time.NewTicker(liveChatty)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-chattyCtx.Done():
				return
			case <-tick.C:
				rt.events.Publish(domain.AgentStreamed{Meta: domain.Meta{Session: sid, Agent: "chatty"}})
			}
		}
	})

	var seen []domain.Liveness
	deadline := time.After(liveWait)
	for len(seen) < 2 {
		select {
		case e := <-sub.C():
			l, _ := e.(domain.AgentLivenessChanged)
			if l.Agent != "hung" {
				t.Fatalf("a busy agent changed liveness: %+v", l)
			}
			seen = append(seen, l.Liveness)
		case <-deadline:
			t.Fatalf("liveness events = %v, want stale then reaped", seen)
		}
	}
	if seen[0] != domain.Stale || seen[1] != domain.Reaped {
		t.Fatalf("liveness events = %v", seen)
	}
	if !errors.Is(context.Cause(hungCtx), liveness.ErrReaped) {
		t.Fatalf("hung agent cause = %v", context.Cause(hungCtx))
	}
	if chattyCtx.Err() != nil {
		t.Fatal("busy agent was stopped")
	}
	close(stop)
	chatty.Done()
}
