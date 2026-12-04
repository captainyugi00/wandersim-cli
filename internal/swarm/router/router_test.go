package router

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/intent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// single answers every prompt with "single".
type single struct{ calls int }

func (s *single) Send(context.Context, string) iter.Seq2[domain.Chunk, error] {
	s.calls++
	return func(yield func(domain.Chunk, error) bool) { yield(domain.TextDelta{Text: "single"}, nil) }
}

// asker answers with a fixed answer and records the question.
type asker struct {
	a   intent.Answer
	err error
	q   *intent.Question
}

func (k *asker) Consent(_ context.Context, q intent.Question) (intent.Answer, error) {
	k.q = &q
	return k.a, k.err
}

// fakeRun publishes a plan's events as an executor would and succeeds,
// or fails with err.
func fakeRun(err error) RunFunc {
	return func(ctx context.Context, p plan.Plan, _ domain.RunID, pub Publisher) (executor.Result, error) {
		pub.Publish(domain.PlanReady{Task: p.Task, Layers: executor.Progress(p, "r")})
		var res executor.Result
		for _, l := range p.Layers {
			pub.Publish(domain.LayerChanged{Layer: l.ID, Status: domain.AgentWorking, Total: len(l.Steps)})
			lr := executor.LayerResult{Layer: l.ID}
			for _, s := range l.Steps {
				id := domain.AgentID("r/" + string(s.ID))
				pub.Publish(domain.AgentStatusChanged{Meta: domain.Meta{Agent: id}, Status: domain.AgentDone})
				pub.Publish(domain.AgentSaid{Meta: domain.Meta{Agent: id}, Text: "verified"})
				lr.Steps = append(lr.Steps, executor.StepResult{Step: s, Agent: id})
			}
			res.Layers = append(res.Layers, lr)
			if err != nil {
				return res, err
			}
			pub.Publish(domain.LayerChanged{Layer: l.ID, Status: domain.AgentDone, Done: len(l.Steps), Total: len(l.Steps)})
		}
		return res, ctx.Err()
	}
}

func newRouter(t *testing.T, ask *asker, run RunFunc) (*Router, *single) {
	t.Helper()
	lex, err := intent.LoadLexicon(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := plan.LoadScripts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	pl, err := plan.NewScripted(scripts)
	if err != nil {
		t.Fatal(err)
	}
	text, err := LoadText(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	labels, err := runs.LoadLabels(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	mgr := runs.New(runs.Options{Max: 2, Clock: ports.SystemClock{}, IDs: ports.RandomIDs{}, Labels: labels})
	t.Cleanup(mgr.Close)
	s := &single{}
	r := &Router{
		Detector: intent.Detector{Classifier: lex, Threshold: 0.6},
		Planner:  pl, AskFirst: true, Run: run, Runs: mgr, Single: s, Text: text,
	}
	if ask != nil {
		r.Asker = ask
	}
	return r, s
}

// collect drains a turn.
func collect(t *testing.T, seq iter.Seq2[domain.Chunk, error]) ([]domain.SwarmProgress, string, error) {
	t.Helper()
	var progress []domain.SwarmProgress
	var text strings.Builder
	for c, err := range seq {
		if err != nil {
			return progress, text.String(), err
		}
		switch c := c.(type) {
		case domain.SwarmProgress:
			progress = append(progress, c)
		case domain.TextDelta:
			text.WriteString(c.Text)
		}
	}
	return progress, text.String(), nil
}

const agenticTask = "refactor and rename the config package, then fix the tests"

func TestRouting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		text   string
		ask    *asker
		swarm  bool
		agents int
	}{
		{name: "chat stays single", text: "what does this repo do?", ask: &asker{a: intent.Answer{Swarm: true}}},
		{name: "declined", text: agenticTask, ask: &asker{a: intent.Answer{Swarm: false}}},
		{name: "accepted at proposed size", text: agenticTask, ask: &asker{a: intent.Answer{Swarm: true}}, swarm: true},
		{name: "accepted with more agents", text: agenticTask, ask: &asker{a: intent.Answer{Swarm: true, Agents: 40}}, swarm: true, agents: 40},
		{name: "no asking", text: agenticTask, swarm: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, s := newRouter(t, tc.ask, fakeRun(nil))
			if tc.ask == nil {
				r.AskFirst = false
			}
			var planned plan.Plan
			run := r.Run
			r.Run = func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
				planned = p
				return run(ctx, p, id, pub)
			}
			progress, text, err := collect(t, r.Send(context.Background(), tc.text))
			if err != nil {
				t.Fatal(err)
			}
			if !tc.swarm {
				if s.calls != 1 || text != "single" || len(progress) != 0 {
					t.Fatalf("single path: calls=%d text=%q progress=%d", s.calls, text, len(progress))
				}
				return
			}
			if s.calls != 0 || len(progress) == 0 {
				t.Fatalf("swarm path: calls=%d progress=%d", s.calls, len(progress))
			}
			if tc.agents > 0 && planned.Steps() != tc.agents {
				t.Fatalf("planned %d agents, want %d", planned.Steps(), tc.agents)
			}
			last := progress[len(progress)-1]
			for _, l := range last.Layers {
				for _, st := range l.Steps {
					if st.Status != domain.AgentDone || st.Note != "verified" {
						t.Fatalf("final progress %+v", st)
					}
				}
			}
			if !strings.Contains(text, "verified across") {
				t.Fatalf("summary %q", text)
			}
			if tc.ask != nil && (tc.ask.q == nil || tc.ask.q.Agents == 0) {
				t.Fatalf("question %+v", tc.ask.q)
			}
		})
	}
}

func TestFailedRunSummarises(t *testing.T) {
	r, _ := newRouter(t, nil, fakeRun(executor.ErrLayerFailed))
	r.AskFirst = false
	_, text, err := collect(t, r.Send(context.Background(), agenticTask))
	if err != nil || !strings.Contains(text, "layer-1") {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

// TestSummaryNamesTheBranch: a run in worktrees ends by naming the
// branch that holds its merged work, or saying no file changed.
func TestSummaryNamesTheBranch(t *testing.T) {
	const branch = "wandersim/s1/run1"
	for _, tc := range []struct {
		name    string
		err     error
		work    executor.Work
		want    string
		without string
	}{
		{name: "merged", work: executor.Work{Branch: branch, Changed: true}, want: "on branch `" + branch + "`"},
		{name: "merged then failed", err: executor.ErrLayerFailed, work: executor.Work{Branch: branch, Changed: true}, want: "on branch `" + branch + "`"},
		{name: "nothing changed", work: executor.Work{Branch: branch}, want: "No files changed.", without: branch},
		{name: "shared workspace", want: "verified across", without: "branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := fakeRun(tc.err)
			r, _ := newRouter(t, nil, func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
				res, err := run(ctx, p, id, pub)
				res.Work = tc.work
				return res, err
			})
			r.AskFirst = false
			_, text, err := collect(t, r.Send(context.Background(), agenticTask))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(text, tc.want) || (tc.without != "" && strings.Contains(text, tc.without)) {
				t.Fatalf("summary %q: want %q, without %q", text, tc.want, tc.without)
			}
		})
	}
}

func TestConsentErrorEndsTurn(t *testing.T) {
	boom := errors.New("boom")
	r, s := newRouter(t, &asker{err: boom}, fakeRun(nil))
	if _, _, err := collect(t, r.Send(context.Background(), agenticTask)); !errors.Is(err, boom) || s.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, s.calls)
	}
}

// TestNotReadyRunsNothing: while Ready fails (no API key), an agentic
// prompt is not classified, planned, put to the user or run, and a plain
// one never reaches the single agent; the turn ends with Ready's error.
func TestNotReadyRunsNothing(t *testing.T) {
	for _, prompt := range []string{agenticTask, "hello there"} {
		ask := &asker{a: intent.Answer{Swarm: true}}
		ran := false
		r, s := newRouter(t, ask, func(context.Context, plan.Plan, domain.RunID, Publisher) (executor.Result, error) {
			ran = true
			return executor.Result{}, nil
		})
		r.Ready = func(context.Context) error { return ports.ErrNoAPIKey }
		_, _, err := collect(t, r.Send(context.Background(), prompt))
		if !errors.Is(err, ports.ErrNoAPIKey) || s.calls != 0 || ask.q != nil || ran || len(r.Runs.Live()) != 0 {
			t.Fatalf("%q: err=%v single=%d asked=%v ran=%v live=%d", prompt, err, s.calls, ask.q != nil, ran, len(r.Runs.Live()))
		}
	}
}

// thinkingPlanner streams a thought through Observe, then plans with
// the scripted planner.
type thinkingPlanner struct{ plan.Planner }

func (p thinkingPlanner) Plan(ctx context.Context, r plan.Request) (plan.Plan, error) {
	if r.Observe != nil && !r.Observe(domain.ThinkingDelta{Text: "slicing"}) {
		return plan.Plan{}, context.Canceled
	}
	return p.Planner.Plan(ctx, r)
}

// TestPlanningStreamsIntoTheTurn: the planning call's thinking is part
// of the turn, and a consumer that stops while it plans ends the turn
// without anything more being yielded.
func TestPlanningStreamsIntoTheTurn(t *testing.T) {
	r, _ := newRouter(t, nil, fakeRun(nil))
	r.AskFirst = false
	r.Planner = thinkingPlanner{r.Planner}
	var first domain.Chunk
	for c, err := range r.Send(context.Background(), agenticTask) {
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = c
		}
	}
	if first != (domain.ThinkingDelta{Text: "slicing"}) {
		t.Fatalf("first chunk %#v, want the planner's thinking", first)
	}
	for c, err := range r.Send(context.Background(), agenticTask) {
		if err != nil || c != (domain.ThinkingDelta{Text: "slicing"}) {
			t.Fatalf("first: %#v %v", c, err)
		}
		break // stop at the thinking: must not panic or start a run
	}
}

// TestStopEarlyJoinsRun: a consumer that stops mid-run cancels the swarm
// and leaves nothing running (goleak checks).
func TestStopEarlyJoinsRun(t *testing.T) {
	started := make(chan struct{})
	r, _ := newRouter(t, nil, func(ctx context.Context, p plan.Plan, _ domain.RunID, pub Publisher) (executor.Result, error) {
		pub.Publish(domain.PlanReady{Layers: executor.Progress(p, "r")})
		close(started)
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	})
	r.AskFirst = false
	for c, err := range r.Send(context.Background(), agenticTask) {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := c.(domain.SwarmProgress); ok {
			break
		}
	}
	<-started
}

func TestLoadText(t *testing.T) {
	if _, err := LoadText(assets.FS()); err != nil {
		t.Fatal(err)
	}
}

// blockingRun publishes its plan, signals started, and runs until ctx
// ends.
func blockingRun(started chan<- domain.RunID) RunFunc {
	return func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
		pub.Publish(domain.PlanReady{Meta: domain.Meta{Run: id}, Layers: executor.Progress(p, string(id))})
		started <- id
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	}
}

// firstProgress pulls a turn until its first progress, then stops it
// the way the shell does: cancel with cause, then stop the iterator.
func firstProgress(t *testing.T, r *Router, cause error) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	next, stop := iter.Pull2(r.Send(ctx, agenticTask))
	for {
		c, err, more := next()
		if err != nil || !more {
			t.Fatalf("turn ended early: %v", err)
		}
		if _, ok := c.(domain.SwarmProgress); ok {
			break
		}
	}
	cancel(cause)
	stop()
}

// TestBackgroundKeepsTheRun: a turn ended with domain.ErrBackground lets
// its run go on; a plain interrupt cancels it.
func TestBackgroundKeepsTheRun(t *testing.T) {
	started := make(chan domain.RunID, 2)
	r, _ := newRouter(t, nil, blockingRun(started))
	r.AskFirst = false
	firstProgress(t, r, domain.ErrBackground)
	id := <-started
	run, ok := r.Runs.Get(id)
	if !ok {
		t.Fatal("a backgrounded run must stay live")
	}
	select {
	case <-run.Done():
		t.Fatal("a backgrounded run must not end with its turn")
	default:
	}
	// A second swarm runs beside it, and stopping its turn cancels it.
	firstProgress(t, r, context.Canceled)
	second := <-started
	if _, ok := r.Runs.Get(second); ok {
		t.Fatal("an interrupted turn must cancel and join its run")
	}
	run.Cancel()
	<-run.Done()
	if run.Status() != domain.RunCancelled {
		t.Fatalf("status %s", run.Status())
	}
}

// TestRunLimit: past swarm.max_runs a swarm prompt fails with ErrLimit
// instead of queueing.
func TestRunLimit(t *testing.T) {
	started := make(chan domain.RunID, 3)
	r, _ := newRouter(t, nil, blockingRun(started))
	r.AskFirst = false
	for range r.Runs.Max() {
		firstProgress(t, r, domain.ErrBackground)
		<-started
	}
	_, _, err := collect(t, r.Send(context.Background(), agenticTask))
	if !errors.Is(err, runs.ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	for _, run := range r.Runs.Live() {
		run.Cancel()
		<-run.Done()
	}
}
