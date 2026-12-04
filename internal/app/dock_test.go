package app

import (
	"context"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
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
	src, stop := newDockSource(swarmRoster(t), reg, clock, time.Minute)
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
