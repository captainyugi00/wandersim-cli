package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
)

// TestConcurrentRuns runs two swarms at once on the mock provider, in
// worktrees under a limit that leaves one worktree over the two runs'
// own. Both finish; every event of a run carries its ID; the roster
// groups each run's agents apart; a third run past swarm.max_runs is
// refused while they run.
func TestConcurrentRuns(t *testing.T) {
	cfg := config.Defaults()
	cfg.Mock.TokenDelay = config.Duration(stressTokenDelay)
	cfg.Swarm.MaxRuns = 2
	cfg.Worktree.MaxActive = cfg.Swarm.MaxRuns + 1
	r := newSwarmRig(t, cfg, true)
	sub, err := r.rt.events.Subscribe(eventBuffer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	mgr, err := newRuns(cfg.Swarm, r.rt)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	const asked = 4
	gate := make(chan struct{})
	agents := 0
	start := func(task string) *runs.Run {
		p := r.plan(t, task, asked)
		agents = p.Steps()
		run, err := mgr.Start(context.Background(), "main-session", task, nil,
			func(ctx context.Context, id domain.RunID, events runs.Publisher) (string, error) {
				<-gate
				_, err := r.sw.executor("main-session", id, events).Run(ctx, p)
				return "", err
			})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	one, two := start("fix the parser"), start("fix the lexer")
	if _, err := mgr.Start(context.Background(), "main-session", "fix more", nil, nil); !errors.Is(err, runs.ErrLimit) {
		t.Fatalf("third run: %v, want ErrLimit", err)
	}
	close(gate)
	for _, run := range []*runs.Run{one, two} {
		select {
		case <-run.Done():
		case <-time.After(2 * time.Minute):
			t.Fatal("run did not finish")
		}
		if _, err := run.Result(); err != nil || run.Status() != domain.RunDone {
			t.Fatalf("run %s: %s %v", run.Label, run.Status(), err)
		}
	}

	owner := map[domain.AgentID]domain.RunID{}
	for len(sub.C()) > 0 {
		e := <-sub.C()
		m := e.EventMeta()
		switch e.(type) {
		case domain.PlanReady, domain.LayerChanged, domain.AgentStatusChanged, domain.AgentSaid, domain.RunChanged:
			if m.Run != one.ID && m.Run != two.ID {
				t.Fatalf("%T without its run: %+v", e, m)
			}
			if m.Agent == "" {
				continue
			}
			if !strings.HasPrefix(string(m.Agent), string(m.Run)+"/") {
				t.Fatalf("agent %s published as run %s", m.Agent, m.Run)
			}
			if prev, ok := owner[m.Agent]; ok && prev != m.Run {
				t.Fatalf("agent %s in two runs", m.Agent)
			}
			owner[m.Agent] = m.Run
		}
	}
	if len(owner) != 2*agents {
		t.Fatalf("%d agents seen, want %d", len(owner), 2*agents)
	}
	waitRoster(t, r, func(list []rosterRun) bool {
		return len(list) == 2 && list[0].agents == agents && list[1].agents == agents &&
			list[0].status == domain.RunDone && list[1].status == domain.RunDone
	})
}

type rosterRun struct {
	agents int
	status domain.RunStatus
}

// waitRoster waits until the roster, which follows the bus on its own
// goroutine, shows what ok wants.
func waitRoster(t *testing.T, r swarmRig, ok func([]rosterRun) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs := r.rt.roster.Runs()
		list := make([]rosterRun, 0, len(runs))
		for _, run := range runs {
			list = append(list, rosterRun{agents: run.Agents, status: run.Status})
		}
		if ok(list) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("roster runs %+v", list)
		}
		select {
		case <-r.rt.roster.Changed():
		case <-time.After(50 * time.Millisecond):
		}
	}
}
