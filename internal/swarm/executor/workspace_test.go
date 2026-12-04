package executor

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// spaces fakes mw/worktree: checkouts are names, at most limit exist at
// once (more wait), and merges of agents in conflict fail.
type spaces struct {
	limit    chan struct{}
	conflict map[domain.AgentID]bool
	none     bool // Open finds no repository

	mu       sync.Mutex
	log      []string
	messages []string // commit and merge messages, in pairs
	active   atomic.Int64
	peak     atomic.Int64
	finished atomic.Int64
	closed   atomic.Int64
}

func newSpaces(limit int) *spaces {
	return &spaces{limit: make(chan struct{}, limit), conflict: map[domain.AgentID]bool{}}
}

func (s *spaces) note(e string) {
	s.mu.Lock()
	s.log = append(s.log, e)
	s.mu.Unlock()
}

func (s *spaces) Open(_ context.Context, run string) (RunSpace, error) {
	if s.none {
		return nil, nil //nolint:nilnil // no repository
	}
	return &runSpace{s: s, dir: "trees/" + run}, nil
}

type runSpace struct {
	s   *spaces
	dir string
}

func (r *runSpace) Dir() string { return r.dir }

func (r *runSpace) Checkout(ctx context.Context, agent domain.AgentID) (Checkout, error) {
	select {
	case r.s.limit <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	n := r.s.active.Add(1)
	for p := r.s.peak.Load(); n > p && !r.s.peak.CompareAndSwap(p, n); p = r.s.peak.Load() {
	}
	r.s.note("checkout:" + string(agent))
	return &checkout{s: r.s, agent: agent}, nil
}

func (r *runSpace) Close(context.Context) (Work, error) {
	r.s.closed.Add(1)
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	changed := slices.ContainsFunc(r.s.log, func(e string) bool { return strings.HasPrefix(e, "merge:") })
	return Work{Branch: "branch/" + r.dir, Changed: changed}, nil
}

type checkout struct {
	s     *spaces
	agent domain.AgentID
	done  atomic.Bool
}

func (c *checkout) Dir() string { return "trees/" + string(c.agent) }

var errConflict = errors.New("conflict in README.md")

func (c *checkout) Merge(_ context.Context, commit, merge string) error {
	if c.s.conflict[c.agent] {
		return errConflict
	}
	c.s.note("merge:" + string(c.agent))
	c.s.mu.Lock()
	c.s.messages = append(c.s.messages, commit, merge)
	c.s.mu.Unlock()
	return nil
}

func (c *checkout) Finish(context.Context) error {
	if c.done.Swap(true) {
		panic("checkout finished twice")
	}
	c.s.active.Add(-1)
	<-c.s.limit
	c.s.finished.Add(1)
	c.s.note("finish:" + string(c.agent))
	return nil
}

func spaceRig(t *testing.T, w *world, sp *spaces, rec *recorder) *Executor {
	t.Helper()
	e := rig(t, w, rec, 0, 0)
	e.o.Workspaces = sp
	e.o.Writers = []plan.Category{plan.Implement, plan.Test}
	return e
}

func categorized(id string, c plan.Category, deps ...string) plan.Step {
	s := step(id, deps...)
	s.Category = c
	return s
}

func TestWritersGetCheckoutsAndMergeBack(t *testing.T) {
	w := newWorld()
	w.dirs = map[domain.StepID]string{}
	sp := newSpaces(4)
	rec := &recorder{}
	p := buildPlan(t, categorized("look", plan.Explore), step("b", "look"), step("c", "look"), categorized("check", plan.Verify, "b", "c"))
	res, err := spaceRig(t, w, sp, rec).Run(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Work != (Work{Branch: "branch/trees/run1", Changed: true}) {
		t.Fatalf("the result names the run's branch: %+v", res.Work)
	}
	want := map[domain.StepID]string{"look": "trees/run1", "b": "trees/run1/b", "c": "trees/run1/c", "check": "trees/run1"}
	for s, dir := range want {
		if w.dirs[s] != dir {
			t.Errorf("step %s worked in %q, want %q", s, w.dirs[s], dir)
		}
	}
	if sp.finished.Load() != 2 || sp.active.Load() != 0 || sp.closed.Load() != 1 {
		t.Fatalf("finished %d, active %d, run closed %d", sp.finished.Load(), sp.active.Load(), sp.closed.Load())
	}
	// Each writer merges before it finishes.
	pos := map[string]int{}
	for i, e := range sp.log {
		pos[e] = i
	}
	for _, a := range []string{"run1/b", "run1/c"} {
		m, ok := pos["merge:"+a]
		if !ok || m > pos["finish:"+a] {
			t.Fatalf("%s did not merge before finishing: %v", a, sp.log)
		}
	}
}

func TestMergeConflictFailsTheStep(t *testing.T) {
	w := newWorld()
	sp := newSpaces(4)
	sp.conflict["run1/b"] = true
	rec := &recorder{}
	p := buildPlan(t, step("a"), step("b"), step("next", "a", "b"))
	res, err := spaceRig(t, w, sp, rec).Run(context.Background(), p)
	// The conflicting step fails; its sibling's work stays merged, and
	// the step that needed both is skipped.
	if !errors.Is(err, domain.ErrPartial) {
		t.Fatalf("err = %v", err)
	}
	if b := res.Layers[0].Steps[1]; !errors.Is(b.Err, ErrMerge) || res.Layers[0].Steps[0].Err != nil {
		t.Fatalf("layer 1 %+v", res.Layers[0].Steps)
	}
	if len(res.Layers) != 2 || !errors.Is(res.Layers[1].Steps[0].Err, ErrSkipped) || slices.Contains(w.log, "start:next") {
		t.Fatal("the step depending on the merge conflict ran")
	}
	var verdict string
	for _, e := range rec.all() {
		if s, ok := e.(domain.AgentSaid); ok && s.Agent == "run1/b" {
			verdict = s.Text
		}
	}
	if !strings.Contains(verdict, "README.md") || !strings.Contains(verdict, "merge") {
		t.Fatalf("conflict verdict %q", verdict)
	}
	if sp.active.Load() != 0 || sp.closed.Load() != 1 {
		t.Fatalf("checkouts left %d, run closed %d", sp.active.Load(), sp.closed.Load())
	}
}

// TestCheckoutsQueueAtTheLimit runs more writers than checkouts: they
// wait their turn and all pass.
func TestCheckoutsQueueAtTheLimit(t *testing.T) {
	w := newWorld()
	sp := newSpaces(2)
	steps := make([]plan.Step, 12)
	for i := range steps {
		steps[i] = step(string(rune('a' + i)))
	}
	res, err := spaceRig(t, w, sp, &recorder{}).Run(context.Background(), buildPlan(t, steps...))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Layers[0].Steps) != 12 || sp.peak.Load() > 2 || sp.finished.Load() != 12 {
		t.Fatalf("peak %d checkouts, %d finished", sp.peak.Load(), sp.finished.Load())
	}
}

func TestCancelledWaitLeavesNoCheckout(t *testing.T) {
	w := newWorld()
	w.block["a"] = true
	sp := newSpaces(1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	e := spaceRig(t, w, sp, &recorder{})
	go func() {
		_, err := e.Run(ctx, buildPlan(t, step("a"), step("b")))
		done <- err
	}()
	for w.working.Load() == 0 {
		// a holds the only checkout; b waits for it.
		runtime.Gosched()
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if sp.active.Load() != 0 || sp.closed.Load() != 1 {
		t.Fatalf("checkouts left %d, run closed %d", sp.active.Load(), sp.closed.Load())
	}
}

// TestReapedAgentFinishesItsCheckout: a reaped writer's checkout is
// still finished, so the cleanup policy applies to it.
func TestReapedAgentFinishesItsCheckout(t *testing.T) {
	w := newWorld()
	w.block["hung"] = true
	live := liveness.New(liveness.Options{
		Sweep: time.Millisecond, StaleAfter: 5 * time.Millisecond, ReapAfter: 5 * time.Millisecond,
		Clock: ports.SystemClock{},
	})
	defer live.Close()
	sp := newSpaces(4)
	ex := spaceRig(t, w, sp, &recorder{})
	ex.o.Leases = live
	if _, err := ex.Run(context.Background(), buildPlan(t, step("hung"))); !errors.Is(err, liveness.ErrReaped) {
		t.Fatalf("err %v", err)
	}
	if sp.finished.Load() != 1 || sp.active.Load() != 0 || sp.closed.Load() != 1 {
		t.Fatalf("finished %d, active %d, run closed %d", sp.finished.Load(), sp.active.Load(), sp.closed.Load())
	}
}

func TestNoRepositorySharesTheWorkspace(t *testing.T) {
	w := newWorld()
	w.dirs = map[domain.StepID]string{}
	sp := newSpaces(1)
	sp.none = true
	res, err := spaceRig(t, w, sp, &recorder{}).Run(context.Background(), buildPlan(t, step("a")))
	if err != nil {
		t.Fatal(err)
	}
	if res.Work != (Work{}) {
		t.Fatalf("a shared workspace has no branch: %+v", res.Work)
	}
	if d, ok := w.dirs["a"]; !ok || d != "" {
		t.Fatalf("dir %q, want the shared workspace", d)
	}
}
