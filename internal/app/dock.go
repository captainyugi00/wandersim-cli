package app

import (
	"context"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
)

// dockSource feeds the thread list from the roster's runs and the registry of
// commands: what runs, and what ended within linger.
type dockSource struct {
	roster *roster.Roster
	procs  *procs.Registry
	clock  ports.Clock
	// linger keeps ended work listed; lingerFailed, failed work.
	linger, lingerFailed time.Duration
	// watch wakes the thread list when the roster changes, beside /agents.
	watch <-chan struct{}
}

var _ tui.DockSource = (*dockSource)(nil)

// newDockSource watches r; stop ends the watch. Ended work lingers as
// cfg says: briefly, and a little longer when it failed.
func newDockSource(r *roster.Roster, p *procs.Registry, clock ports.Clock, cfg config.Dock) (src *dockSource, stop func()) {
	watch, stop := r.Watch()
	return &dockSource{
		roster: r, procs: p, clock: clock, watch: watch,
		linger: cfg.Linger.Std(), lingerFailed: cfg.LingerFailed.Std(),
	}, stop
}

// recent reports whether something that ended at ended still shows;
// failed work lingers longer.
func (s *dockSource) recent(ended, now time.Time, failed bool) bool {
	linger := s.linger
	if failed {
		linger = s.lingerFailed
	}
	return ended.IsZero() || now.Sub(ended) < linger
}

// Runs implements tui.DockSource.
func (s *dockSource) Runs() []tui.DockRun {
	now := s.clock.Now()
	runs := s.roster.Runs()
	out := make([]tui.DockRun, 0, len(runs))
	for _, r := range runs {
		if r.Status.Terminal() && !s.recent(r.Ended, now, r.Status != domain.RunDone) {
			continue
		}
		label := r.Label
		if label == "" {
			label = string(r.Run)
		}
		out = append(out, tui.DockRun{
			ID: r.Run, Label: label, Status: r.Status, Agents: r.Agents, Active: r.Active, Done: r.Done,
			Failed: r.Failed, Stale: r.Stale, Elapsed: r.Elapsed(now),
		})
	}
	return out
}

// Agents implements tui.DockSource: one window of a run's agents.
func (s *dockSource) Agents(run domain.RunID, offset, limit int) ([]tui.DockAgent, int) {
	now := s.clock.Now()
	list, total := s.roster.RunAgents(run, offset, limit)
	out := make([]tui.DockAgent, len(list))
	for i, a := range list {
		activity := a.Activity
		if a.Status == domain.AgentFailed && a.Note != "" {
			// A failed agent's line says why, e.g. "upstream unavailable:
			// 502 upstream_unavailable" or "skipped: depends on naming".
			activity = a.Note
		}
		out[i] = tui.DockAgent{
			ID: a.Agent, Status: a.Status, Liveness: a.Liveness, Layer: a.Layer, Step: a.Step, Role: a.Category,
			Activity: activity, Elapsed: a.Elapsed(now), Tokens: a.Tokens,
		}
	}
	return out, total
}

// Commands implements tui.DockSource.
func (s *dockSource) Commands() []tui.DockCommand {
	now := s.clock.Now()
	list := s.procs.List()
	out := make([]tui.DockCommand, 0, len(list))
	for _, p := range list {
		if p.State.Ended() && !s.recent(p.Ended, now, p.State != domain.ProcessDone) {
			continue
		}
		out = append(out, tui.DockCommand{
			ID: p.ID, Agent: p.Agent, Call: p.Call, Command: p.Command, State: p.State, Exit: p.Exit,
			Elapsed: p.Elapsed(now), Long: p.Long, Stale: p.Stale, Tail: p.Tail,
		})
	}
	return out
}

// Wait implements tui.DockSource.
func (s *dockSource) Wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-s.watch:
		return true
	case <-s.procs.Changed():
		return true
	}
}

// Kill implements tui.DockSource. The registry stops only what our
// agents started.
func (s *dockSource) Kill(id domain.ProcessID) error { return s.procs.Kill(id) }
