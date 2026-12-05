package app

import (
	"context"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
)

// stepClock is a clock the test moves.
type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { return c.now }

func TestDockSource(t *testing.T) {
	clock := &stepClock{now: time.Unix(1000, 0)}
	o := procs.OptionsFrom(config.Defaults().Processes)
	o.Now = clock.Now
	reg := procs.New(o)
	reg.Start("r1/a1", "go vet ./...", "", nil).Finish(0, false)
	clock.now = clock.now.Add(time.Hour)
	killed := false
	running := reg.Start("r1/a2", "go test ./...", "", func() { killed = true })
	src, stop := newDockSource(swarmRoster(t), reg, clock, config.Defaults().UI.Dock)
	defer stop()

	runs := src.Runs()
	if len(runs) != 1 || runs[0].ID != "r1" || runs[0].Label != "rename close" || runs[0].Agents != 3 || runs[0].Active != 2 {
		t.Fatalf("running runs show, long-done ones do not: %+v", runs)
	}
	agents, total := src.Agents("r1", 1, 1)
	if total != 3 || len(agents) != 1 {
		t.Fatalf("one window of agents: %d of %d", len(agents), total)
	}
	cmds := src.Commands()
	if len(cmds) != 1 || cmds[0].ID != running.ID() {
		t.Fatalf("running commands show, long-ended ones do not: %+v", cmds)
	}
	if err := src.Kill(cmds[0].ID); err != nil || !killed {
		t.Fatalf("kill reaches the registry: %v", err)
	}
	if err := src.Kill("nope"); err == nil {
		t.Fatal("never stops what our agents did not start")
	}
	if !src.Wait(context.Background()) {
		t.Fatal("a pending change wakes the dock")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for src.Wait(ctx) {
		// Earlier changes drain first; then only the ended context is left.
	}
}

// TestDockSaysWhyAnAgentFailed: a failed agent's line is its failure
// note, such as the upstream that stayed down.
func TestDockSaysWhyAnAgentFailed(t *testing.T) {
	r := swarmRoster(t)
	const why = "upstream unavailable: 502 upstream_unavailable"
	r.Apply(domain.AgentStatusChanged{Meta: domain.Meta{Agent: "r1/a3", Run: "r1"}, Status: domain.AgentFailed, Note: why})
	src, stop := newDockSource(r, procs.New(procs.OptionsFrom(config.Defaults().Processes)), &stepClock{now: time.Unix(1000, 0)}, config.Defaults().UI.Dock)
	defer stop()
	agents, _ := src.Agents("r1", 0, 3)
	for _, a := range agents {
		if a.ID == "r1/a3" {
			if a.Activity != why {
				t.Fatalf("failed agent's line %q", a.Activity)
			}
			return
		}
	}
	t.Fatalf("agent missing: %+v", agents)
}

// TestDockLinger shows finished commands drop after ui.dock.linger and
// failed ones after the longer ui.dock.linger_failed, on a fake clock.
func TestDockLinger(t *testing.T) {
	cfg := config.Defaults().UI.Dock
	clock := &stepClock{now: time.Unix(1000, 0)}
	o := procs.OptionsFrom(config.Defaults().Processes)
	o.Now = clock.Now
	reg := procs.New(o)
	running := reg.Start("main", "sleep 60", "", nil)
	for i := range 8 {
		reg.Start("main", "find src -type f | wc -l", "", nil).Finish(i%2, false)
	}
	src, stop := newDockSource(swarmRoster(t), reg, clock, cfg)
	defer stop()

	count := func() (all, failed int) {
		for _, c := range src.Commands() {
			all++
			if c.State == domain.ProcessFailed {
				failed++
			}
		}
		return all, failed
	}
	if all, failed := count(); all != 9 || failed != 4 {
		t.Fatalf("just ended, every command lingers: %d listed, %d failed", all, failed)
	}
	clock.now = clock.now.Add(cfg.Linger.Std())
	if all, failed := count(); all != 5 || failed != 4 {
		t.Fatalf("after the linger only failed and running ones stay: %d listed, %d failed", all, failed)
	}
	clock.now = clock.now.Add(cfg.LingerFailed.Std())
	cmds := src.Commands()
	if len(cmds) != 1 || cmds[0].ID != running.ID() {
		t.Fatalf("after the failed linger only running work is listed: %+v", cmds)
	}
}
