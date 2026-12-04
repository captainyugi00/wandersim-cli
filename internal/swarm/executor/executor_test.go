package executor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/verify"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(0, 0) }

type ids struct{ n atomic.Int64 }

func (i *ids) NewID() string { return "run" + strconv.FormatInt(i.n.Add(1), 10) }

// recorder keeps every event.
type recorder struct {
	mu     sync.Mutex
	events []domain.Event
}

func (r *recorder) Publish(e domain.Event) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return 1
}

func (r *recorder) all() []domain.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.Event(nil), r.events...)
}

// world is a fake swarm: agents log their work, block when asked, and a
// verifier fails steps a set number of times.
type world struct {
	mu       sync.Mutex
	log      []string // "start:<step>" / "end:<step>"
	prompts  map[domain.StepID][]string
	fails    map[domain.StepID]int // verification failures before a pass
	block    map[domain.StepID]bool
	spawnErr map[domain.StepID]error
	// dirs records where each step's agent was spawned, when set.
	dirs    map[domain.StepID]string
	working atomic.Int64
	peak    atomic.Int64
	closed  atomic.Int64
	quiet   bool // skip the log, for benchmarks
}

func newWorld() *world {
	return &world{
		prompts: map[domain.StepID][]string{}, fails: map[domain.StepID]int{},
		block: map[domain.StepID]bool{}, spawnErr: map[domain.StepID]error{},
	}
}

func (w *world) note(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.quiet {
		w.log = append(w.log, s)
	}
}

func (w *world) Spawn(_ context.Context, _ domain.AgentID, s plan.Step, dir string) (Agent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.spawnErr[s.ID]; err != nil {
		return nil, err
	}
	if w.dirs != nil {
		w.dirs[s.ID] = dir
	}
	return &fakeAgent{w: w, step: s}, nil
}

type fakeAgent struct {
	w    *world
	step plan.Step
}

func (a *fakeAgent) Work(ctx context.Context, prompt string) (string, error) {
	w := a.w
	n := w.working.Add(1)
	defer w.working.Add(-1)
	for {
		p := w.peak.Load()
		if n <= p || w.peak.CompareAndSwap(p, n) {
			break
		}
	}
	w.note("start:" + string(a.step.ID))
	w.mu.Lock()
	if !w.quiet {
		w.prompts[a.step.ID] = append(w.prompts[a.step.ID], prompt)
	}
	block := w.block[a.step.ID]
	w.mu.Unlock()
	if block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	w.note("end:" + string(a.step.ID))
	return "did " + string(a.step.ID), ctx.Err()
}

func (a *fakeAgent) Close() { a.w.closed.Add(1) }

func (w *world) Verify(ctx context.Context, t verify.Target) (verify.Report, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fails[t.Step.ID] > 0 {
		w.fails[t.Step.ID]--
		return verify.Report{Verdicts: []verify.Verdict{{Verifier: "test", Detail: "FAIL " + string(t.Step.ID)}}}, ctx.Err()
	}
	return verify.Report{Verdicts: []verify.Verdict{{Verifier: "test", Passed: true}}}, ctx.Err()
}

func text(t testing.TB) Text {
	t.Helper()
	tx, err := LoadText(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

// rig builds an executor over a real governor.
func rig(t testing.TB, w *world, events Publisher, retry, maxAlive int) *Executor {
	t.Helper()
	gov := governor.New(context.Background(), config.Defaults().Runtime, nil)
	t.Cleanup(gov.Close)
	return New(Options{
		Spawner: w, Verifier: w, Pool: gov, Slots: gov, Changes: NewChanges(), Events: events,
		Clock: clock{}, IDs: &ids{}, Text: text(t), Session: "s", RetryBudget: retry, MaxAlive: maxAlive,
	})
}

func buildPlan(t testing.TB, steps ...plan.Step) plan.Plan {
	t.Helper()
	p, err := plan.Build("fix the bug", steps)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func step(id string, deps ...string) plan.Step {
	s := plan.Step{ID: domain.StepID(id), Category: plan.Implement, Brief: "brief " + id}
	for _, d := range deps {
		s.Deps = append(s.Deps, domain.StepID(d))
	}
	return s
}

func TestLayersRunInOrder(t *testing.T) {
	w := newWorld()
	rec := &recorder{}
	p := buildPlan(t, step("a"), step("b"), step("c", "a", "b"), step("d", "c"))
	res, err := rig(t, w, rec, 1, 0).Run(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Layers) != 3 || w.closed.Load() != 4 {
		t.Fatalf("%d layers, %d agents closed", len(res.Layers), w.closed.Load())
	}
	// Every step of a layer ends before any step of the next starts.
	pos := map[string]int{}
	for i, s := range w.log {
		pos[s] = i
	}
	if pos["start:c"] < pos["end:a"] || pos["start:c"] < pos["end:b"] || pos["start:d"] < pos["end:c"] {
		t.Fatalf("layers overlapped: %v", w.log)
	}
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Err != nil || s.Attempts != 1 || !s.Report.Passed() || s.Answer != "did "+string(s.Step.ID) {
				t.Fatalf("step %+v", s)
			}
			if s.Agent != domain.AgentID("run1/"+string(s.Step.ID)) {
				t.Fatalf("agent id %q", s.Agent)
			}
		}
	}
	if got := w.prompts["a"][0]; !strings.Contains(got, "fix the bug") || !strings.Contains(got, "brief a") || !strings.Contains(got, "implement") {
		t.Fatalf("step prompt %q", got)
	}

	// Event contract: each layer goes working → done; each agent idle →
	// working → verifying → done, with a verdict said.
	var layers []string
	statuses := map[domain.AgentID][]string{}
	said := 0
	joined := map[domain.AgentID]domain.LayerID{}
	all := rec.all()
	ready, ok := all[0].(domain.PlanReady)
	if !ok || len(ready.Layers) != 3 || ready.Layers[1].Steps[0].Agent != "run1/c" || ready.Layers[1].Steps[0].Category != "implement" {
		t.Fatalf("first event should be PlanReady with agents assigned: %#v", all[0])
	}
	for _, e := range all {
		switch e := e.(type) {
		case domain.LayerChanged:
			if e.Agent != "" {
				joined[e.Agent] = e.Layer
				continue
			}
			layers = append(layers, fmt.Sprintf("%s:%s:%d/%d", e.Layer, e.Status, e.Done, e.Total))
		case domain.AgentStatusChanged:
			statuses[e.Agent] = append(statuses[e.Agent], e.Status.String())
		case domain.AgentSaid:
			said++
		}
	}
	if layers[0] != "layer-1:working:0/2" || layers[len(layers)-1] != "layer-3:done:1/1" {
		t.Fatalf("layer events %v", layers)
	}
	if got := strings.Join(statuses["run1/c"], ","); got != "idle,working,verifying,done" {
		t.Fatalf("agent c statuses %s", got)
	}
	if len(joined) != 4 || joined["run1/d"] != "layer-3" {
		t.Fatalf("agents joining layers: %v", joined)
	}
	if said != 4 {
		t.Fatalf("%d verdicts said, want 4", said)
	}
}

func TestFailedVerificationRetries(t *testing.T) {
	w := newWorld()
	w.fails["a"] = 2
	rec := &recorder{}
	res, err := rig(t, w, rec, 2, 0).Run(context.Background(), buildPlan(t, step("a")))
	if err != nil {
		t.Fatal(err)
	}
	s := res.Layers[0].Steps[0]
	if s.Attempts != 3 || !s.Report.Passed() {
		t.Fatalf("step %+v", s)
	}
	if got := w.prompts["a"]; len(got) != 3 || !strings.Contains(got[1], "FAIL a") {
		t.Fatalf("retry prompts %q should carry the failure", got)
	}
}

func TestExhaustedRetriesHaltTheLayer(t *testing.T) {
	w := newWorld()
	w.fails["bad"] = 99
	w.block["slow"] = true
	rec := &recorder{}
	p := buildPlan(t, step("bad"), step("slow"), step("next", "bad", "slow"))
	ex := rig(t, w, rec, 1, 0)
	ex.o.OnStepFailure = config.StepFailureHalt
	res, err := ex.Run(context.Background(), p)
	if !errors.Is(err, ErrLayerFailed) || !errors.Is(err, ErrVerification) {
		t.Fatalf("err %v", err)
	}
	if len(res.Layers) != 1 {
		t.Fatalf("later layers ran: %d", len(res.Layers))
	}
	bad, slow := res.Layers[0].Steps[0], res.Layers[0].Steps[1]
	if bad.Attempts != 2 || !errors.Is(bad.Err, ErrVerification) {
		t.Fatalf("bad %+v", bad)
	}
	if !errors.Is(slow.Err, ErrHalted) || !errors.Is(slow.Err, domain.ErrStepFailed) {
		t.Fatalf("slow should be halted by the failed step: %+v", slow)
	}
	if len(w.prompts["next"]) != 0 {
		t.Fatal("next layer started")
	}
	if len(res.Layers[0].Failed()) != 2 {
		t.Fatalf("failed %v", res.Layers[0].Failed())
	}
	last := rec.all()[len(rec.all())-1]
	if lc, ok := last.(domain.LayerChanged); !ok || lc.Status != domain.AgentFailed {
		t.Fatalf("last event %#v", last)
	}
}

func TestSpawnErrorFailsTheLayer(t *testing.T) {
	w := newWorld()
	boom := errors.New("no session")
	w.spawnErr["a"] = boom
	ex := rig(t, w, nil, 1, 0)
	ex.o.OnStepFailure = config.StepFailureHalt
	_, err := ex.Run(context.Background(), buildPlan(t, step("a")))
	if !errors.Is(err, boom) || !errors.Is(err, ErrLayerFailed) {
		t.Fatalf("err %v", err)
	}
	// With continue, a run whose only step failed passed nothing.
	_, err = rig(t, w, nil, 1, 0).Run(context.Background(), buildPlan(t, step("a")))
	if !errors.Is(err, boom) || !errors.Is(err, ErrNothingPassed) || errors.Is(err, domain.ErrPartial) {
		t.Fatalf("err %v", err)
	}
}

func TestCancelStopsEverything(t *testing.T) {
	w := newWorld()
	steps := make([]plan.Step, 50)
	for i := range steps {
		steps[i] = step(fmt.Sprintf("s%d", i))
		w.block[steps[i].ID] = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	ex := rig(t, w, nil, 1, 0)
	done := make(chan error, 1)
	go func() {
		_, err := ex.Run(ctx, buildPlan(t, steps...))
		done <- err
	}()
	for w.working.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop")
	}
	if n := w.working.Load(); n != 0 {
		t.Fatalf("%d agents still working after Run returned", n)
	}
}

// TestReapedAgentFailsTheLayer: an agent that goes silent is reaped by
// the liveness tracker; its step fails with ErrReaped (not as halted),
// and the layer with it. Waiting for a model slot does not count.
func TestReapedAgentFailsTheLayer(t *testing.T) {
	w := newWorld()
	w.block["hung"] = true
	live := liveness.New(liveness.Options{
		Sweep: time.Millisecond, StaleAfter: 5 * time.Millisecond, ReapAfter: 5 * time.Millisecond,
		Clock: ports.SystemClock{},
	})
	defer live.Close()
	ex := rig(t, w, nil, 1, 0)
	ex.o.Leases = live
	ex.o.OnStepFailure = config.StepFailureHalt
	res, err := ex.Run(context.Background(), buildPlan(t, step("hung"), step("fine")))
	if !errors.Is(err, ErrLayerFailed) || !errors.Is(err, liveness.ErrReaped) {
		t.Fatalf("err %v", err)
	}
	if got := res.Layers[0].Steps[0].Err; !errors.Is(got, liveness.ErrReaped) || errors.Is(got, ErrHalted) {
		t.Fatalf("hung step err %v", got)
	}
	if len(live.Agents()) != 0 {
		t.Fatalf("leases left: %v", live.Agents())
	}
}

func TestMaxAliveCapsAgents(t *testing.T) {
	w := newWorld()
	steps := make([]plan.Step, 40)
	for i := range steps {
		steps[i] = step(fmt.Sprintf("s%d", i))
	}
	if _, err := rig(t, w, nil, 0, 3).Run(context.Background(), buildPlan(t, steps...)); err != nil {
		t.Fatal(err)
	}
	if p := w.peak.Load(); p > 3 {
		t.Fatalf("peak %d agents working, cap 3", p)
	}
}

func TestChangesTrackFileWrites(t *testing.T) {
	c := NewChanges()
	c.Publish(domain.FileWritten{Meta: domain.Meta{Agent: "a"}, Path: "x.go"})
	c.Publish(domain.FileWritten{Meta: domain.Meta{Agent: "a"}, Path: "x.go"})
	c.Publish(domain.FileWritten{Meta: domain.Meta{Agent: "a"}, Path: "y.go"})
	c.Publish(domain.AgentSaid{Meta: domain.Meta{Agent: "a"}})
	if got := c.Changed("a"); strings.Join(got, ",") != "x.go,y.go" {
		t.Fatalf("changed %v", got)
	}
	c.Forget("a")
	if len(c.Changed("a")) != 0 {
		t.Fatal("forgotten agent still has changes")
	}
}

func TestLoadTextRejectsIncomplete(t *testing.T) {
	if _, err := LoadText(fstest.MapFS{TextFile: {Data: []byte(`{"step":"x","retry":"x","verified":"x","conflict":"x"}`)}}); !errors.Is(err, ErrText) {
		t.Fatalf("incomplete copy accepted: %v", err)
	}
}

// BenchmarkRun1000 runs a 1000-step layer of instant agents through the
// governor: the executor's own overhead per agent.
func BenchmarkRun1000(b *testing.B) {
	w := newWorld()
	steps := make([]plan.Step, 1000)
	for i := range steps {
		steps[i] = step(fmt.Sprintf("s%d", i))
	}
	p := buildPlan(b, steps...)
	w.quiet = true
	ex := rig(b, w, nil, 1, 0)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ex.Run(context.Background(), p); err != nil {
			b.Fatal(err)
		}
	}
}
