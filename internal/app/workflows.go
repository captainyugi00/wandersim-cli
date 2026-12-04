package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/world"
)

// workflowsHost is /workflows' host: the live roster's runs, each with
// a world following the bus, or a demo of several synthetic swarms on a
// roster of their own.
type workflowsHost struct {
	worlds *worldHost
	live   *roster.Roster
	events *bus.Bus[domain.Event]
	clock  ports.Clock
	// agents is the live roster as /agents sees it.
	agents commands.AgentsHost
	// focus opens the focus view of an agent in host; set once the
	// commands exist.
	focus func(host commands.AgentsHost, id domain.AgentID) commands.Outcome
}

// errDemoMail is why a demo agent takes no message: nothing reads it.
var errDemoMail = errors.New("a demo agent reads no messages")

// demoAgents is a demo roster as /agents sees it: watched, not written
// to.
type demoAgents struct{ *roster.Roster }

func (demoAgents) Post(domain.AgentID, string) error           { return errDemoMail }
func (demoAgents) Diff(domain.AgentID) (domain.DiffStat, bool) { return domain.DiffStat{}, false }

func (h *workflowsHost) layout(cfg config.Config, swarmsKey string) commands.WorkflowsLayout {
	w := cfg.UI.Workflows
	return commands.WorkflowsLayout{
		SideMinWidth: w.SideMinWidth, ListRatio: w.ListRatio, ListMinRows: w.ListMinRows, SelectorWidth: w.SelectorWidth,
		SwarmsKey: swarmsKey,
		Agents:    h.worlds.limits(),
		Runs:      commands.DemoLimits{Default: cfg.World.Demo.Runs, Max: cfg.World.Demo.MaxRuns},
	}
}

// Live implements commands.WorkflowsHost.
func (h *workflowsHost) Live() (commands.Swarms, error) {
	return &liveSwarms{h: h}, nil
}

// Demo implements commands.WorkflowsHost: runs demos of agents agents
// each, numbered from 1, already announced.
func (h *workflowsHost) Demo(agents, runs int) (commands.Swarms, error) {
	cfg := h.worlds.cfg
	text := h.worlds.content.Demo()
	d := &demoSwarms{
		h: h, roster: roster.New(roster.OptionsFrom(cfg.Roster)), buffer: cfg.Bus.SubscriberBuffer,
		feeds: map[chan domain.Event]domain.RunID{},
	}
	for i := range runs {
		id := domain.RunID(demoRunPrefix + strconv.Itoa(i+1))
		d.runs = append(d.runs, &demoRun{
			id: id, label: fmt.Sprintf(text.Run, i+1), task: text.Task,
			demo: world.NewRunDemo(h.worlds.content, cfg.World.Demo, agents, id, uint64(i)),
		})
	}
	d.Tick(h.clock.Now())
	return d, nil
}

// demoRunPrefix starts a demo run's ID.
const demoRunPrefix = "demo-"

// focusIn opens the focus view of agent in host.
func (h *workflowsHost) focusIn(host commands.AgentsHost, agent domain.AgentID) commands.Outcome {
	if h.focus == nil {
		return commands.None{}
	}
	return h.focus(host, agent)
}

// sceneOf builds run's world from what r knows of it: its plan, laid
// out from its agents' layers and steps, and each agent's status, then
// follows feed for news of the run.
func (h *workflowsHost) sceneOf(r *roster.Roster, run domain.RunID, demo bool, feed <-chan domain.Event, unsubscribe func()) *world.Scene {
	agents, total := r.RunAgents(run, 0, 0)
	agents, _ = r.RunAgents(run, 0, max(total, len(agents)))
	o := h.worlds.options()
	plan := planOf(agents)
	o.Plan, o.Feed, o.Unsubscribe, o.Demo = &plan, feed, unsubscribe, demo
	o.Accept = func(e domain.Event) bool { return inRun(e, run) }
	s := world.NewScene(o)
	prime := make([]domain.Event, 0, len(agents))
	for _, a := range agents {
		prime = append(prime, domain.AgentStatusChanged{
			Meta: domain.Meta{At: a.Last, Session: a.Session, Agent: a.Agent, Run: run}, Status: a.Status, Note: a.Note,
		})
	}
	s.Prime(prime)
	return s
}

// inRun reports whether e is news of run: it carries the run, or its
// agent is one of the run's steps.
func inRun(e domain.Event, run domain.RunID) bool {
	m := e.EventMeta()
	return m.Run == run || strings.HasPrefix(string(m.Agent), string(run)+"/")
}

// planOf lays a world out from a run's agents, layer by layer in the
// order they first appear.
func planOf(agents []roster.Summary) world.Plan {
	var plan world.Plan
	index := map[domain.LayerID]int{}
	for _, a := range agents {
		i, ok := index[a.Layer]
		if !ok {
			i = len(plan.Layers)
			index[a.Layer] = i
			plan.Layers = append(plan.Layers, world.Layer{ID: a.Layer, Name: string(a.Layer)})
		}
		plan.Layers[i].Steps = append(plan.Layers[i].Steps, world.Step{
			ID: a.Step, Category: world.Category(a.Category), Agent: a.Agent,
		})
	}
	return plan
}

// liveSwarms are the session's swarm runs as the live roster has them.
type liveSwarms struct{ h *workflowsHost }

func (s *liveSwarms) Runs() []roster.Run { return s.h.live.Runs() }

func (s *liveSwarms) RunAgents(run domain.RunID, offset, limit int) ([]roster.Summary, int) {
	return s.h.live.RunAgents(run, offset, limit)
}

func (s *liveSwarms) Changed() <-chan struct{} { return s.h.live.Changed() }

// Scene opens a run's world following the bus.
func (s *liveSwarms) Scene(run domain.RunID) (commands.RunScene, error) {
	cfg := s.h.worlds.cfg
	sub, err := s.h.events.Subscribe(cfg.Bus.SubscriberBuffer, nil)
	if err != nil {
		return nil, err
	}
	return s.h.sceneOf(s.h.live, run, false, sub.C(), sub.Close), nil
}

func (s *liveSwarms) Focus(_ context.Context, agent domain.AgentID) commands.Outcome {
	return s.h.focusIn(s.h.agents, agent)
}

func (*liveSwarms) Tick(time.Time) {}
func (*liveSwarms) Running() bool  { return false }
func (*liveSwarms) Close()         {}

// demoRun is one synthetic swarm.
type demoRun struct {
	id          domain.RunID
	label, task string
	demo        *world.Demo
	started     bool
	ended       bool
}

// demoSwarms play several demos on a private roster, ticked by the
// view: each tick applies what the demos have due and hands it to the
// open worlds.
type demoSwarms struct {
	h      *workflowsHost
	roster *roster.Roster
	runs   []*demoRun
	buffer int

	mu    sync.Mutex
	feeds map[chan domain.Event]domain.RunID
}

func (d *demoSwarms) Runs() []roster.Run { return d.roster.Runs() }

func (d *demoSwarms) RunAgents(run domain.RunID, offset, limit int) ([]roster.Summary, int) {
	return d.roster.RunAgents(run, offset, limit)
}

func (d *demoSwarms) Changed() <-chan struct{} { return d.roster.Changed() }

// Scene opens a demo run's world, fed by the ticks.
func (d *demoSwarms) Scene(run domain.RunID) (commands.RunScene, error) {
	feed := make(chan domain.Event, d.buffer)
	d.mu.Lock()
	d.feeds[feed] = run
	d.mu.Unlock()
	return d.h.sceneOf(d.roster, run, true, feed, func() {
		d.mu.Lock()
		delete(d.feeds, feed)
		d.mu.Unlock()
	}), nil
}

// Focus opens a demo agent's focus view on the demo roster: it can be
// watched, not written to.
func (d *demoSwarms) Focus(_ context.Context, agent domain.AgentID) commands.Outcome {
	return d.h.focusIn(demoAgents{d.roster}, agent)
}

// Tick applies every demo's due events.
func (d *demoSwarms) Tick(now time.Time) {
	for _, r := range d.runs {
		meta := domain.Meta{At: now, Session: domain.SessionID(d.h.worlds.content.Demo().Session), Run: r.id}
		if !r.started {
			r.started = true
			d.publish(r.id, domain.RunChanged{Meta: meta, Label: r.label, Task: r.task, Status: domain.RunRunning})
			d.publish(r.id, r.demo.Started(now))
		}
		for _, e := range r.demo.Due(now) {
			d.publish(r.id, e)
		}
		if !r.ended && !r.demo.Running() {
			r.ended = true
			d.publish(r.id, domain.RunChanged{Meta: meta, Label: r.label, Task: r.task, Status: domain.RunDone})
		}
	}
}

// publish applies e to the roster and offers it to run's open worlds;
// a full world drops it, as a bus subscriber would.
func (d *demoSwarms) publish(run domain.RunID, e domain.Event) {
	d.roster.Apply(e)
	d.mu.Lock()
	defer d.mu.Unlock()
	for feed, r := range d.feeds {
		if r != run {
			continue
		}
		select {
		case feed <- e:
		default:
		}
	}
}

// Running reports whether a demo has more to play.
func (d *demoSwarms) Running() bool {
	for _, r := range d.runs {
		if !r.ended {
			return true
		}
	}
	return false
}

func (d *demoSwarms) Close() { d.roster.Close() }
