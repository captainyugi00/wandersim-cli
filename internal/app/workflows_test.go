package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func newFlows(t *testing.T) (*workflowsHost, *bus.Bus[domain.Event], *roster.Roster) {
	t.Helper()
	cfg := config.Defaults()
	events := bus.New[domain.Event]()
	t.Cleanup(events.Close)
	worlds, err := newWorldHost(cfg, events)
	if err != nil {
		t.Fatal(err)
	}
	live := roster.New(roster.OptionsFrom(cfg.Roster))
	t.Cleanup(live.Close)
	h := &workflowsHost{worlds: worlds, live: live, events: events, clock: fixedClock{time.Unix(0, 0)}}
	h.focus = func(_ commands.AgentsHost, id domain.AgentID) commands.Outcome {
		return commands.Notice{Text: string(id)}
	}
	return h, events, live
}

// A live run's world starts from what the roster knows and follows the
// bus for that run only.
func TestWorkflowsLiveScene(t *testing.T) {
	h, events, live := newFlows(t)
	meta := domain.Meta{At: time.Unix(1, 0), Session: "s", Run: "r1"}
	a, other := domain.AgentID("r1/build"), domain.AgentID("r2/build")
	for _, e := range []domain.Event{
		domain.RunChanged{Meta: meta, Label: "fix it", Status: domain.RunRunning},
		domain.PlanReady{Meta: meta, Layers: []domain.LayerProgress{{Layer: "l1", Steps: []domain.StepProgress{{Step: "build", Agent: a, Category: "implement"}}}}},
	} {
		live.Apply(e)
	}
	s, err := h.Live()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if runs := s.Runs(); len(runs) != 1 || runs[0].Label != "fix it" {
		t.Fatalf("runs %+v", runs)
	}
	scene, err := s.Scene("r1")
	if err != nil {
		t.Fatal(err)
	}
	m := meta
	m.Agent = a
	events.Publish(domain.AgentStatusChanged{Meta: m, Status: domain.AgentWorking})
	m.Agent, m.Run = other, "r2"
	events.Publish(domain.AgentStatusChanged{Meta: m, Status: domain.AgentWorking})
	now := time.Unix(2, 0)
	scene.Tick(now)
	scene.Tick(now.Add(time.Second))
	scene.Pick(a)
	out := ansi.Strip(strings.Join(scene.Lines(kittest.New(t, "mono"), 100, 0), "\n"))
	if !strings.Contains(out, string(a)) || strings.Contains(out, string(other)) {
		t.Fatalf("the run's world shows its agents only:\n%s", out)
	}
	scene.Close()
	if n := events.Stats().Subscribers; n != 0 {
		t.Fatalf("%d subscribers after close", n)
	}
	if n, ok := s.Focus(context.Background(), a).(commands.Notice); !ok || n.Text != string(a) {
		t.Fatal("enter opens the live focus view")
	}
}

// The demo plays several labelled runs to the end on a roster of its
// own.
func TestWorkflowsDemo(t *testing.T) {
	h, _, live := newFlows(t)
	d, err := h.Demo(6, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	runs := d.Runs()
	if len(runs) != 3 || runs[0].Label == runs[1].Label || runs[0].Agents != 6 {
		t.Fatalf("three demo runs of six agents: %+v", runs)
	}
	if len(live.Runs()) != 0 {
		t.Fatal("the demo leaves the live roster alone")
	}
	scene, err := d.Scene(runs[1].Run)
	if err != nil {
		t.Fatal(err)
	}
	defer scene.Close()
	now := time.Unix(0, 0)
	for i := 0; d.Running() && i < 10_000; i++ {
		now = now.Add(time.Second)
		d.Tick(now)
		scene.Tick(now)
	}
	if d.Running() {
		t.Fatal("the demo ends")
	}
	for _, r := range d.Runs() {
		if r.Status != domain.RunDone || r.Tokens == 0 {
			t.Fatalf("run %s: %s, %d tokens", r.Label, r.Status, r.Tokens)
		}
	}
	agents, _ := d.RunAgents(runs[0].Run, 0, 1)
	if n, ok := d.Focus(context.Background(), agents[0].Agent).(commands.Notice); !ok || n.Text != string(agents[0].Agent) {
		t.Fatal("a demo agent opens in the focus view")
	}
	if err := (demoAgents{}).Post(agents[0].Agent, "hi"); err == nil {
		t.Fatal("a demo agent takes no mail")
	}
}
