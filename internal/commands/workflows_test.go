package commands

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/roster"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

// runScene draws a box naming its run and the agent it highlights.
type runScene struct {
	run           domain.RunID
	picked        domain.AgentID
	closed        bool
	width, height int
}

func (s *runScene) Lines(_ *kit.Kit, width, height int) []string {
	out := make([]string, 0, height)
	for i := range height {
		line := "~"
		if i == 0 {
			line = fmt.Sprintf("world %s · %s", s.run, s.picked)
		}
		out = append(out, ansi.Truncate(line, width, ""))
	}
	return out
}
func (s *runScene) Resize(w, h int)          { s.width, s.height = w, h }
func (*runScene) Tick(time.Time)             {}
func (*runScene) Animating() bool            { return false }
func (*runScene) Wait(context.Context) bool  { return false }
func (s *runScene) Close()                   { s.closed = true }
func (*runScene) Select(int)                 {}
func (*runScene) ToggleThinking()            {}
func (s *runScene) Selected() domain.AgentID { return s.picked }
func (s *runScene) Pick(id domain.AgentID)   { s.picked = id }
func (*runScene) Height(height int) int      { return min(height, 6) }

// swarmsFake is Swarms over a real roster with fake worlds.
type swarmsFake struct {
	*roster.Roster
	scenes  []*runScene
	focused []domain.AgentID
	closed  bool
}

func (f *swarmsFake) Scene(run domain.RunID) (RunScene, error) {
	s := &runScene{run: run}
	f.scenes = append(f.scenes, s)
	return s, nil
}

func (f *swarmsFake) Focus(_ context.Context, id domain.AgentID) Outcome {
	f.focused = append(f.focused, id)
	return Open{View: &focusFake{id: id}}
}
func (*swarmsFake) Tick(time.Time) {}
func (*swarmsFake) Running() bool  { return false }
func (f *swarmsFake) Close()       { f.closed = true }

// focusFake stands in for the agents focus view: esc closes it.
type focusFake struct{ id domain.AgentID }

func (f *focusFake) Lines(*kit.Kit, int) []string { return []string{"focus " + string(f.id)} }
func (*focusFake) Type(string)                    {}
func (*focusFake) Nav(_ context.Context, n Nav) (Outcome, bool) {
	if n == NavCancel {
		return None{}, true
	}
	return nil, false
}

// newSwarms is a roster with runs runs of agents agents each, every
// third one done and the first stale.
func newSwarms(t *testing.T, runs, agents int) *swarmsFake {
	t.Helper()
	r := roster.New(roster.Options{History: 1024, MaxAgents: 256, MaxRuns: 8, PreviewRunes: 40})
	t.Cleanup(r.Close)
	statuses := []domain.AgentStatus{domain.AgentWorking, domain.AgentVerifying, domain.AgentDone}
	for n := range runs {
		run := domain.RunID(fmt.Sprintf("run-%d", n+1))
		at := time.Unix(int64(10+n), 0)
		meta := domain.Meta{At: at, Session: "s1", Run: run}
		r.Apply(domain.RunChanged{Meta: meta, Label: fmt.Sprintf("swarm %d", n+1), Status: domain.RunRunning})
		layers := []domain.LayerProgress{{Layer: "layer-1"}, {Layer: "layer-2"}}
		for i := range agents {
			step := domain.StepID(fmt.Sprintf("step-%02d", i+1))
			l := &layers[i%2]
			l.Steps = append(l.Steps, domain.StepProgress{Step: step, Agent: domain.AgentID(string(run) + "/" + string(step)), Category: "implement"})
		}
		r.Apply(domain.PlanReady{Meta: meta, Layers: layers})
		for i := range agents {
			m := meta
			m.Agent = domain.AgentID(fmt.Sprintf("%s/step-%02d", run, i+1))
			r.Apply(domain.AgentStatusChanged{Meta: m, Status: statuses[i%3], Note: "patch the parser"})
			r.Apply(domain.UsageRecorded{Meta: m, Usage: domain.Usage{OutputTokens: int64(100 * (i + 1))}, Cost: domain.Micros(50 * (i + 1))})
			if i == 0 {
				r.Apply(domain.AgentLivenessChanged{Meta: m, Liveness: domain.Stale})
			}
		}
	}
	return &swarmsFake{Roster: r}
}

type flowsHost struct {
	live *swarmsFake
	demo [2]int
}

func (h *flowsHost) Live() (Swarms, error) { return h.live, nil }
func (h *flowsHost) Demo(agents, runs int) (Swarms, error) {
	h.demo = [2]int{agents, runs}
	return h.live, nil
}

var flowsLayout = WorkflowsLayout{
	SideMinWidth: 120, ListRatio: 0.55, ListMinRows: 8, SelectorWidth: 76, SwarmsKey: "s",
	Agents: DemoLimits{Default: 8, Max: 40}, Runs: DemoLimits{Default: 3, Max: 6},
}

func openFlows(t *testing.T, h *flowsHost, width, height int) *workflowsView {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, WorkflowsName), Workflows(h, flowsLayout))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := mustRun(t, s, "/workflows").(Open)
	if !ok {
		t.Fatal("/workflows opens a view")
	}
	v := o.View.(*workflowsView)
	v.Resize(width, height)
	v.Tick(time.Unix(100, 0))
	return v
}

func renderFlows(t *testing.T, v *workflowsView) string {
	t.Helper()
	lines := v.Lines(kittest.New(t, "mono"), v.width)
	if len(lines) > v.height {
		t.Fatalf("%d lines in a height of %d", len(lines), v.height)
	}
	return ansi.Strip(strings.Join(lines, "\n"))
}

func TestWorkflowsOneRun(t *testing.T) {
	h := &flowsHost{live: newSwarms(t, 1, 5)}
	v := openFlows(t, h, 150, 20)
	for _, ok := range []bool{is[Ticker](v), is[Animator](v), is[Waker](v), is[Closer](v), is[Sizer](v), is[Pager](v), is[Scroller](v), is[Clicker](v), is[Actor](v)} {
		if !ok {
			t.Fatal("/workflows is a live, sized, scrolling, clickable view with keys of its own")
		}
	}
	out := renderFlows(t, v)
	golden.Assert(t, "workflows_one_run", out)
	if strings.Contains(out, "s swarms") {
		t.Fatal("one run hints no selector")
	}
	if !v.Act(ViewSwarms) || v.selector {
		t.Fatal("with one run the swarms key opens nothing")
	}
	if got := h.live.scenes[0].picked; got != "run-1/step-01" {
		t.Fatalf("the world highlights the selected agent, got %q", got)
	}
	v.Nav(context.Background(), NavDown)
	if got := h.live.scenes[0].picked; got != "run-1/step-03" {
		t.Fatalf("moving the list moves the world's highlight, got %q", got)
	}
}

func TestWorkflowsNarrow(t *testing.T) {
	v := openFlows(t, &flowsHost{live: newSwarms(t, 1, 5)}, 80, 20)
	golden.Assert(t, "workflows_narrow", renderFlows(t, v))
}

func TestWorkflowsEmpty(t *testing.T) {
	v := openFlows(t, &flowsHost{live: newSwarms(t, 0, 0)}, 100, 12)
	out := renderFlows(t, v)
	golden.Assert(t, "workflows_empty", out)
	if !strings.Contains(out, "/workflows demo") {
		t.Fatal("the empty state says how to start")
	}
}

func TestWorkflowsScrolledList(t *testing.T) {
	v := openFlows(t, &flowsHost{live: newSwarms(t, 1, 40)}, 150, 16)
	v.Page(PageDown)
	v.Nav(context.Background(), NavDown)
	golden.Assert(t, "workflows_scrolled", renderFlows(t, v))
}

func TestWorkflowsSelector(t *testing.T) {
	h := &flowsHost{live: newSwarms(t, 3, 4)}
	v := openFlows(t, h, 150, 20)
	ctx := context.Background()
	if v.run != "run-3" {
		t.Fatalf("opens on the newest run, got %s", v.run)
	}
	if !strings.Contains(renderFlows(t, v), "s swarms") {
		t.Fatal("several runs hint the swarms key")
	}
	if v.selector {
		t.Fatal("the selector is hidden by default")
	}

	// Opens on the current run, and takes the keys.
	v.Act(ViewSwarms)
	if !v.selector || v.pick.Sel != 2 {
		t.Fatalf("open %v on %d", v.selector, v.pick.Sel)
	}
	golden.Assert(t, "workflows_selector", renderFlows(t, v))
	v.Nav(ctx, NavUp)
	v.Nav(ctx, NavUp)
	if v.pick.Sel != 0 || v.list.Sel != 0 || v.run != "run-3" {
		t.Fatal("arrows move the selector, not the list")
	}

	// Enter shows the run and closes the selector.
	v.Nav(ctx, NavSelect)
	if v.selector || v.run != "run-1" {
		t.Fatalf("enter picks: open %v run %s", v.selector, v.run)
	}
	if !h.live.scenes[0].closed || h.live.scenes[1].run != "run-1" {
		t.Fatal("switching runs swaps the world")
	}

	// Esc closes it without switching; the key toggles it too.
	v.Act(ViewSwarms)
	v.Nav(ctx, NavDown)
	v.Nav(ctx, NavCancel)
	if v.selector || v.run != "run-1" {
		t.Fatal("esc closes the selector and keeps the run")
	}
	v.Act(ViewSwarms)
	v.Act(ViewSwarms)
	if v.selector {
		t.Fatal("the swarms key closes the selector")
	}
	if _, done := v.Nav(ctx, NavCancel); !done || !h.live.closed {
		t.Fatal("esc without the selector leaves /workflows")
	}
}

func TestWorkflowsEveryAgentByKeys(t *testing.T) {
	const agents = 57
	h := &flowsHost{live: newSwarms(t, 2, agents)}
	ctx := context.Background()
	for _, run := range []int{0, 1} {
		v := openFlows(t, h, 100, 18)
		v.Act(ViewSwarms)
		v.pick.Sel = 0
		for range run {
			v.Nav(ctx, NavDown)
		}
		v.Nav(ctx, NavSelect)
		seen := map[domain.AgentID]bool{}
		for range agents {
			id := v.selected()
			seen[id] = true
			if !strings.Contains(renderFlows(t, v), string(id[strings.LastIndex(string(id), "/")+1:])) {
				t.Fatalf("selected %s is not on screen", id)
			}
			v.Nav(ctx, NavDown)
		}
		if len(seen) != agents {
			t.Fatalf("run %d: reached %d of %d agents by arrows", run, len(seen), agents)
		}
		v.Page(PageTop)
		if v.list.Sel != 0 {
			t.Fatal("home goes to the first agent")
		}
		v.Page(PageBottom)
		if v.list.Sel != agents-1 {
			t.Fatal("end goes to the last agent")
		}
		v.Close()
	}
}

func TestWorkflowsFocusAndBack(t *testing.T) {
	h := &flowsHost{live: newSwarms(t, 1, 6)}
	v := openFlows(t, h, 150, 20)
	ctx := context.Background()
	v.Nav(ctx, NavDown)
	v.Nav(ctx, NavDown)
	v.Nav(ctx, NavSelect)
	if len(h.live.focused) != 1 || h.live.focused[0] != "run-1/step-05" {
		t.Fatalf("enter steps into the selected agent: %v", h.live.focused)
	}
	if out := renderFlows(t, v); out != "focus run-1/step-05" {
		t.Fatalf("the focus view fills the screen: %q", out)
	}
	if v.Act(ViewSwarms) {
		t.Fatal("the focus view keeps its typing")
	}
	if _, done := v.Nav(ctx, NavCancel); done {
		t.Fatal("esc in the focus view returns to /workflows")
	}
	if v.child != nil || v.selected() != "run-1/step-05" {
		t.Fatal("back on the same selection")
	}
}

func TestWorkflowsMouse(t *testing.T) {
	h := &flowsHost{live: newSwarms(t, 1, 30)}
	v := openFlows(t, h, 150, 16)
	ctx := context.Background()
	top := v.listTop()
	v.Click(ctx, top+3)
	if v.list.Sel != 3 {
		t.Fatalf("a click selects its row, got %d", v.list.Sel)
	}
	v.Click(ctx, top+3)
	if len(h.live.focused) != 1 {
		t.Fatal("a click on the selected row opens it")
	}
	v.Nav(ctx, NavCancel)
	v.Scroll(5)
	if v.list.Sel != 8 {
		t.Fatalf("the wheel scrolls the list, got %d", v.list.Sel)
	}
}

func TestWorkflowsDemoArgs(t *testing.T) {
	h := &flowsHost{live: newSwarms(t, 0, 0)}
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, WorkflowsName), Workflows(h, flowsLayout))
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := mustRun(t, s, "/workflows demo 12 4").(Open); !ok || h.demo != [2]int{12, 4} {
		t.Fatalf("demo sizes: %v", h.demo)
	} else {
		o.View.(Closer).Close()
	}
	if o, ok := mustRun(t, s, "/workflows demo").(Open); !ok || h.demo != [2]int{8, 3} {
		t.Fatalf("demo defaults: %v", h.demo)
	} else {
		o.View.(Closer).Close()
	}
	if n, ok := mustRun(t, s, "/workflows demo 5 9").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatal("too many demo runs is refused")
	}
}
