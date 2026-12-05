package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/chat"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/consent"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/executor"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/runs"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// single answers every prompt, and every wake, with "single".
type single struct{ calls, wakes int }

func (s *single) Send(context.Context, string) iter.Seq2[domain.Chunk, error] {
	s.calls++
	return func(yield func(domain.Chunk, error) bool) { yield(domain.TextDelta{Text: "single"}, nil) }
}

func (s *single) Wake(context.Context) iter.Seq2[domain.Chunk, error] {
	s.wakes++
	return func(yield func(domain.Chunk, error) bool) { yield(domain.TextDelta{Text: "single"}, nil) }
}

// asker answers with a fixed answer and records the question.
type asker struct {
	a   consent.Answer
	err error
	q   *consent.Question
}

func (k *asker) Consent(_ context.Context, q consent.Question) (consent.Answer, error) {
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
				lr.Steps = append(lr.Steps, executor.StepResult{
					Step: s, Agent: id, Attempts: 1, Answer: "answer of " + string(s.ID),
					Usage: domain.Usage{InputTokens: 10, OutputTokens: 5}, Cost: 3,
				})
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
	r := &Router{Planner: pl, AskFirst: true, Run: run, Runs: mgr, Single: s, Text: text, AnswerRunes: 600}
	if ask != nil {
		r.Asker = ask
	}
	return r, s
}

const (
	task = "refactor and rename the config package, then fix the tests"
	call = domain.ToolCallID("call-1")
)

// swarmReq is the swarm tool call a main agent makes for task.
func swarmReq() tools.SpawnRequest {
	return tools.SpawnRequest{Caller: "main", Call: call, Task: task}
}

// turn runs req as a tool call inside a turn: what the tool shows is
// yielded, then its result as text.
func turn(ctx context.Context, r *Router, req tools.SpawnRequest) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		live := true
		show := func(c domain.Chunk) bool {
			live = live && yield(c, nil)
			return live
		}
		out, err := r.Spawn(chat.WithShow(ctx, show), req)
		if !live {
			return
		}
		if out != "" && !yield(domain.TextDelta{Text: out}, nil) {
			return
		}
		if err != nil {
			yield(nil, err)
		}
	}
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

// decode reads a report.
func decode(t *testing.T, text string) report {
	t.Helper()
	var rep report
	if err := json.Unmarshal([]byte(text), &rep); err != nil {
		t.Fatalf("report %q: %v", text, err)
	}
	return rep
}

// TestEveryPromptGoesToTheMainAgent: no word starts a swarm by itself;
// the main agent gets the prompt and decides.
func TestEveryPromptGoesToTheMainAgent(t *testing.T) {
	r, s := newRouter(t, &asker{a: consent.Answer{Swarm: true}}, fakeRun(nil))
	for i, prompt := range []string{"fix bug refactor implement test build", task, "what does this repo do?"} {
		progress, text, err := collect(t, r.Send(context.Background(), prompt))
		if err != nil || text != "single" || len(progress) != 0 || s.calls != i+1 || len(r.Runs.Live()) != 0 {
			t.Fatalf("%q: err=%v text=%q progress=%d calls=%d live=%d", prompt, err, text, len(progress), s.calls, len(r.Runs.Live()))
		}
	}
}

func TestSpawn(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ask       *asker
		req       func(tools.SpawnRequest) tools.SpawnRequest
		maxAgents int
		swarm     bool
		agents    int
	}{
		{name: "declined", ask: &asker{a: consent.Answer{Swarm: false}}},
		{name: "accepted at proposed size", ask: &asker{a: consent.Answer{Swarm: true}}, swarm: true},
		{name: "accepted with more agents", ask: &asker{a: consent.Answer{Swarm: true, Agents: 40}}, swarm: true, agents: 40},
		{name: "no asking", swarm: true},
		{
			name: "size asked for", swarm: true, agents: 9,
			req: func(r tools.SpawnRequest) tools.SpawnRequest { r.Agents = 9; return r },
		},
		{
			name: "size capped by max_agents", swarm: true, agents: 8, maxAgents: 8,
			req: func(r tools.SpawnRequest) tools.SpawnRequest { r.Agents = 50; return r },
		},
		{
			name: "one sub-agent", swarm: true, agents: 1, ask: &asker{a: consent.Answer{Swarm: true, Agents: 7}},
			req: func(r tools.SpawnRequest) tools.SpawnRequest {
				r.Single, r.Category, r.Scope = true, "explore", []string{"internal/**"}
				return r
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, s := newRouter(t, tc.ask, fakeRun(nil))
			r.MaxAgents = tc.maxAgents
			if tc.ask == nil {
				r.AskFirst = false
			}
			var planned plan.Plan
			run := r.Run
			r.Run = func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
				planned = p
				return run(ctx, p, id, pub)
			}
			req := swarmReq()
			if tc.req != nil {
				req = tc.req(req)
			}
			progress, text, err := collect(t, turn(context.Background(), r, req))
			if err != nil {
				t.Fatal(err)
			}
			if s.calls != 0 {
				t.Fatalf("the single agent was called %d times", s.calls)
			}
			if !tc.swarm {
				if text != r.Text.Declined || len(progress) != 0 || planned.Steps() != 0 {
					t.Fatalf("declined: text=%q progress=%d", text, len(progress))
				}
				return
			}
			if len(progress) == 0 || progress[0].Call != call || progress[0].Label == "" {
				t.Fatalf("progress %+v must name the call and the run", progress)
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
			rep := decode(t, text)
			steps := 0
			for _, l := range rep.Layers {
				for _, st := range l.Steps {
					steps++
					if !st.Passed || st.Answer != "answer of "+string(st.Step) || st.Attempts != 1 {
						t.Fatalf("step report %+v", st)
					}
				}
			}
			if rep.Status != "done" || rep.Label != last.Label || steps != planned.Steps() ||
				!strings.Contains(rep.Summary, "verified across") || rep.Usage == nil || rep.Usage.InputTokens != int64(10*steps) {
				t.Fatalf("report %+v", rep)
			}
			if tc.ask != nil && (tc.ask.q == nil || tc.ask.q.Agents == 0) {
				t.Fatalf("question %+v", tc.ask.q)
			}
		})
	}
}

// TestOneAgentIsNotPlanned: the agent tool runs one step of its
// category without a planning call; an unknown category is an error.
func TestOneAgentIsNotPlanned(t *testing.T) {
	r, _ := newRouter(t, nil, fakeRun(nil))
	r.AskFirst = false
	r.Planner = failingPlanner{}
	req := tools.SpawnRequest{Caller: "main", Call: call, Task: "map the packages", Single: true, Category: "explore"}
	_, text, err := collect(t, turn(context.Background(), r, req))
	if err != nil {
		t.Fatal(err)
	}
	if rep := decode(t, text); len(rep.Layers) != 1 || len(rep.Layers[0].Steps) != 1 || rep.Layers[0].Steps[0].Category != "explore" {
		t.Fatalf("report %+v", rep)
	}
	req.Category = "dance"
	if _, _, err := collect(t, turn(context.Background(), r, req)); err == nil {
		t.Fatal("an unknown category must fail the call")
	}
}

type failingPlanner struct{}

func (failingPlanner) Plan(context.Context, plan.Request) (plan.Plan, error) {
	return plan.Plan{}, errors.New("planned")
}

func TestFailedRunReports(t *testing.T) {
	r, _ := newRouter(t, nil, fakeRun(executor.ErrLayerFailed))
	r.AskFirst = false
	_, text, err := collect(t, turn(context.Background(), r, swarmReq()))
	if !errors.Is(err, executor.ErrLayerFailed) {
		t.Fatalf("a failed run's call must fail: %v", err)
	}
	if rep := decode(t, text); rep.Status != "failed" || !strings.Contains(rep.Summary, "layer-1") {
		t.Fatalf("report %+v", rep)
	}
}

// TestPartialRunReports: a run where some steps passed reports partial,
// keeps the passing answers, names the failed steps and why, and the
// call itself succeeds.
func TestPartialRunReports(t *testing.T) {
	upstream := fmt.Errorf("%w: wandersim api: 502 upstream_unavailable", executor.ErrUpstream)
	r, _ := newRouter(t, nil, func(context.Context, plan.Plan, domain.RunID, Publisher) (executor.Result, error) {
		return executor.Result{Layers: []executor.LayerResult{{Layer: "layer-1", Steps: []executor.StepResult{
			{Step: plan.Step{ID: "naming", Category: plan.Explore}, Attempts: 3, Err: upstream, Note: "upstream unavailable: 502 upstream_unavailable"},
			{Step: plan.Step{ID: "signals", Category: plan.Explore}, Attempts: 1, Answer: "signals map"},
		}}}}, fmt.Errorf("%w: 1 of 2 steps failed", domain.ErrPartial)
	})
	r.AskFirst = false
	_, text, err := collect(t, turn(context.Background(), r, swarmReq()))
	if err != nil {
		t.Fatalf("a partial run's call must succeed: %v", err)
	}
	rep := decode(t, text)
	if rep.Status != "partial" || !strings.Contains(rep.Summary, "1 of 2") ||
		!strings.Contains(rep.Summary, "naming (upstream unavailable: 502 upstream_unavailable)") {
		t.Fatalf("report %+v", rep)
	}
	steps := rep.Layers[0].Steps
	if steps[1].Answer != "signals map" || !steps[1].Passed || steps[0].Passed || !strings.Contains(steps[0].Error, "upstream unavailable") {
		t.Fatalf("steps %+v", steps)
	}
}

// TestCancelledRunSaysWhy: a run stopped because its turn was
// interrupted reports the cause, not "context canceled".
func TestCancelledRunSaysWhy(t *testing.T) {
	started := make(chan struct{})
	r, _ := newRouter(t, nil, func(ctx context.Context, p plan.Plan, _ domain.RunID, pub Publisher) (executor.Result, error) {
		pub.Publish(domain.PlanReady{Layers: executor.Progress(p, "r")})
		close(started)
		<-ctx.Done()
		return executor.Result{}, context.Cause(ctx)
	})
	r.AskFirst = false
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		<-started
		cancel(domain.ErrInterrupted)
	}()
	_, _, err := collect(t, turn(ctx, r, swarmReq()))
	if !errors.Is(err, domain.ErrInterrupted) || err.Error() != "cancelled by the user" {
		t.Fatalf("err %v", err)
	}
}

// TestSummaryNamesTheBranch: a run in worktrees reports the branch that
// holds its merged work, or that no file changed.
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
		{name: "nothing changed", work: executor.Work{Branch: branch}, want: "No files changed.", without: "on branch"},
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
			_, text, _ := collect(t, turn(context.Background(), r, swarmReq()))
			rep := decode(t, text)
			if !strings.Contains(rep.Summary, tc.want) || (tc.without != "" && strings.Contains(rep.Summary, tc.without)) {
				t.Fatalf("summary %q: want %q, without %q", rep.Summary, tc.want, tc.without)
			}
			if rep.Branch != tc.work.Branch || rep.Changed != tc.work.Changed {
				t.Fatalf("report %+v, want work %+v", rep, tc.work)
			}
		})
	}
}

func TestConsentErrorFailsTheCall(t *testing.T) {
	boom := errors.New("boom")
	r, _ := newRouter(t, &asker{err: boom}, fakeRun(nil))
	if _, _, err := collect(t, turn(context.Background(), r, swarmReq())); !errors.Is(err, boom) || len(r.Runs.Live()) != 0 {
		t.Fatalf("err=%v", err)
	}
}

// TestNotReadyRunsNothing: while Ready fails (no API key), a prompt never
// reaches the main agent; the turn ends with Ready's error.
func TestNotReadyRunsNothing(t *testing.T) {
	r, s := newRouter(t, nil, fakeRun(nil))
	r.Ready = func(context.Context) error { return ports.ErrNoAPIKey }
	_, _, err := collect(t, r.Send(context.Background(), task))
	if !errors.Is(err, ports.ErrNoAPIKey) || s.calls != 0 {
		t.Fatalf("err=%v single=%d", err, s.calls)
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
// of the caller's turn, and a consumer that stops while it plans ends
// the call without a run.
func TestPlanningStreamsIntoTheTurn(t *testing.T) {
	r, _ := newRouter(t, nil, fakeRun(nil))
	r.AskFirst = false
	r.Planner = thinkingPlanner{r.Planner}
	var first domain.Chunk
	for c, err := range turn(context.Background(), r, swarmReq()) {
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
	for c, err := range turn(context.Background(), r, swarmReq()) {
		if err != nil || c != (domain.ThinkingDelta{Text: "slicing"}) {
			t.Fatalf("first: %#v %v", c, err)
		}
		break // stop at the thinking: must not panic or start a run
	}
	if len(r.Runs.Live()) != 0 {
		t.Fatal("no run may start")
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
	for c, err := range turn(context.Background(), r, swarmReq()) {
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := c.(domain.SwarmProgress); ok && len(p.Layers) > 0 {
			break
		}
	}
	<-started
	if len(r.Runs.Live()) != 0 {
		t.Fatal("the run must be cancelled and joined")
	}
}

func TestLoadText(t *testing.T) {
	if _, err := LoadText(assets.FS()); err != nil {
		t.Fatal(err)
	}
}

// gatedRun publishes its plan, signals started, and finishes as fakeRun
// once release closes; it stops early when ctx ends.
func gatedRun(started chan<- domain.RunID, release <-chan struct{}) RunFunc {
	done := fakeRun(nil)
	return func(ctx context.Context, p plan.Plan, id domain.RunID, pub Publisher) (executor.Result, error) {
		pub.Publish(domain.PlanReady{Meta: domain.Meta{Run: id}, Layers: executor.Progress(p, string(id))})
		started <- id
		select {
		case <-release:
			return done(ctx, p, id, pub)
		case <-ctx.Done():
			return executor.Result{}, ctx.Err()
		}
	}
}

// mailbox records delivered letters.
type mailbox struct {
	mu      sync.Mutex
	letters []string
	to      []domain.AgentID
	got     chan struct{}
}

func newMailbox() *mailbox { return &mailbox{got: make(chan struct{}, 8)} }

func (m *mailbox) Post(_, to domain.AgentID, text string) error {
	m.mu.Lock()
	m.letters, m.to = append(m.letters, text), append(m.to, to)
	m.mu.Unlock()
	m.got <- struct{}{}
	return nil
}

// mainOnly detaches the main agent's runs, as the shell does.
func mainOnly(caller domain.AgentID) bool { return caller == "main" }

// detached starts a detached swarm for the main agent and returns its
// first report and run once the run is going.
func detached(t *testing.T, r *Router, started <-chan domain.RunID) (report, *runs.Run) {
	t.Helper()
	progress, text, err := collect(t, turn(context.Background(), r, swarmReq()))
	if err != nil {
		t.Fatal(err)
	}
	rep := decode(t, text)
	id := <-started
	if rep.Run != id || rep.Label == "" || rep.Note != r.Text.Background || len(progress) != 1 || progress[0].Label != rep.Label {
		t.Fatalf("report %+v progress %+v", rep, progress)
	}
	run, ok := r.Runs.Get(id)
	if !ok {
		t.Fatal("the run must still be live")
	}
	return rep, run
}

// TestDetachedReturnsAtOnce: the main agent's swarm returns its id,
// label and plan as soon as it starts, and the run goes on. Its report
// is held when it ends, Reports says so, and the next turn, woken or
// the user's, shows its outcome and posts it to the caller's mailbox
// before the agent answers.
func TestDetachedReturnsAtOnce(t *testing.T) {
	for _, woken := range []bool{true, false} {
		started, release := make(chan domain.RunID, 1), make(chan struct{})
		r, s := newRouter(t, nil, gatedRun(started, release))
		r.AskFirst = false
		box := newMailbox()
		r.Deliver, r.Detach = box.Post, mainOnly
		rep, run := detached(t, r, started)
		if len(rep.Plan) == 0 || len(rep.Plan[0].Steps) == 0 || rep.Plan[0].Steps[0].Category == "" {
			t.Fatalf("the first report must show the plan: %+v", rep)
		}
		if r.Pending() {
			t.Fatal("nothing is pending while the run goes")
		}
		close(release)
		<-r.Reports()
		<-run.Done()
		if !r.Pending() || len(box.letters) != 0 {
			t.Fatalf("the report must wait for a turn: pending %v letters %d", r.Pending(), len(box.letters))
		}
		seq := r.Wake(context.Background())
		if !woken {
			seq = r.Send(context.Background(), "what's new?")
		}
		var reported []domain.RunReported
		for c, err := range seq {
			if err != nil {
				t.Fatal(err)
			}
			if rr, ok := c.(domain.RunReported); ok {
				if s.calls+s.wakes != 0 {
					t.Fatal("the outcome must show before the agent answers")
				}
				reported = append(reported, rr)
			}
		}
		if len(reported) != 1 || reported[0].Label != rep.Label || reported[0].Status != domain.RunDone || r.Pending() {
			t.Fatalf("reported %+v pending %v", reported, r.Pending())
		}
		if len(box.letters) != 1 || box.to[0] != "main" || !strings.Contains(box.letters[0], `"status":"done"`) ||
			!strings.Contains(box.letters[0], rep.Label) {
			t.Fatalf("letters %q to %v", box.letters, box.to)
		}
		if woken && s.wakes != 1 || !woken && s.calls != 1 {
			t.Fatalf("woken %v: wakes %d calls %d", woken, s.wakes, s.calls)
		}
	}
}

// TestWaitRun: wait_run follows a detached run in the waiting turn and
// returns its report, which is then not held for another turn; the
// user speaking ends a wait with the run still going, and so does the
// timeout.
func TestWaitRun(t *testing.T) {
	started, release := make(chan domain.RunID, 1), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	box := newMailbox()
	r.Deliver, r.Detach = box.Post, mainOnly
	rep, run := detached(t, r, started)
	if _, err := r.Wait(context.Background(), tools.WaitRequest{Caller: "main", Run: "nope"}); !errors.Is(err, ErrNoRun) {
		t.Fatalf("err = %v, want ErrNoRun", err)
	}

	// The user speaks: the wait ends, the run goes on.
	type result struct {
		text string
		err  error
	}
	waited := make(chan result, 1)
	go func() {
		text, err := r.Wait(context.Background(), tools.WaitRequest{Caller: "main", Call: "w", Run: rep.Run})
		waited <- result{text, err}
	}()
	for !r.Interject() {
		runtime.Gosched()
	}
	got := <-waited
	if got.err != nil || decode(t, got.text).Note != r.Text.UserSpoke || run.Status().Terminal() {
		t.Fatalf("interrupted wait: %+v", got)
	}
	if r.Interject() {
		t.Fatal("nobody waits any more")
	}

	// Timed out: still going.
	text, err := r.Wait(context.Background(), tools.WaitRequest{Caller: "main", Timeout: time.Millisecond})
	if err != nil || decode(t, text).Note != r.Text.Waited {
		t.Fatalf("timed out wait: %q %v", text, err)
	}

	// Waited to the end: the report comes back and nothing is held.
	go func() {
		text, err := r.Wait(context.Background(), tools.WaitRequest{Caller: "main", Call: "w"})
		waited <- result{text, err}
	}()
	close(release)
	got = <-waited
	if got.err != nil || decode(t, got.text).Status != "done" || len(decode(t, got.text).Layers) == 0 {
		t.Fatalf("finished wait: %+v", got)
	}
	<-run.Done()
	if r.Pending() || len(box.letters) != 0 {
		t.Fatalf("a waited-for report is not held again: pending %v letters %d", r.Pending(), len(box.letters))
	}
}

// TestTwoDetachedRuns: two runs go on at once and both reports reach
// the next turn, in the order they started.
func TestTwoDetachedRuns(t *testing.T) {
	started, release := make(chan domain.RunID, 2), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	box := newMailbox()
	r.Deliver, r.Detach = box.Post, mainOnly
	first, one := detached(t, r, started)
	second, two := detached(t, r, started)
	close(release)
	<-one.Done()
	<-two.Done()
	var labels []string
	for c, err := range r.Wake(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		if rr, ok := c.(domain.RunReported); ok {
			labels = append(labels, rr.Label)
		}
	}
	if len(labels) != 2 || labels[0] != first.Label || labels[1] != second.Label || len(box.letters) != 2 {
		t.Fatalf("reported %v, letters %d", labels, len(box.letters))
	}
}

// pullUntilRunning pulls a tool call's turn until the run's plan is
// shown, then stops it the way the shell does: cancel with cause, then
// stop the iterator. It returns what the call returned.
func pullUntilRunning(t *testing.T, r *Router, cause error) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	next, stop := iter.Pull2(turn(ctx, r, swarmReq()))
	for {
		c, err, more := next()
		if err != nil || !more {
			t.Fatalf("turn ended early: %v", err)
		}
		if p, ok := c.(domain.SwarmProgress); ok && len(p.Layers) > 0 {
			break
		}
	}
	cancel(cause)
	stop()
}

// TestSentToTheBackground: a turn ended with domain.ErrBackground lets
// its run go on and the report reaches the caller as a letter; a plain
// interrupt cancels the run.
func TestSentToTheBackground(t *testing.T) {
	started, release := make(chan domain.RunID, 2), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	box := newMailbox()
	r.Deliver = box.Post
	pullUntilRunning(t, r, domain.ErrBackground)
	id := <-started
	run, ok := r.Runs.Get(id)
	if !ok {
		t.Fatal("a backgrounded run must stay live")
	}
	// A second swarm runs beside it, and stopping its turn cancels it.
	pullUntilRunning(t, r, context.Canceled)
	second := <-started
	if _, ok := r.Runs.Get(second); ok {
		t.Fatal("an interrupted turn must cancel and join its run")
	}
	close(release)
	<-box.got
	<-run.Done()
	if run.Status() != domain.RunDone || len(box.letters) != 1 {
		t.Fatalf("status %s letters %d", run.Status(), len(box.letters))
	}
}

// TestLetterFits: a background report is cut to mailbox.max_letter.
func TestLetterFits(t *testing.T) {
	started, release := make(chan domain.RunID, 1), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	box := newMailbox()
	r.Deliver, r.MaxLetter = box.Post, 700
	r.Detach = mainOnly
	_, run := detached(t, r, started)
	close(release)
	<-run.Done()
	if _, _, err := collect(t, r.Wake(context.Background())); err != nil {
		t.Fatal(err)
	}
	if len(box.letters) != 1 || len(box.letters[0]) > r.MaxLetter {
		t.Fatalf("letter of %d bytes, limit %d", len(box.letters[0]), r.MaxLetter)
	}
}

// TestNesting: at swarm.nesting 0 only the main agent may spawn; a step
// agent of a live run is refused, and allowed one level more at 1.
func TestNesting(t *testing.T) {
	started, release := make(chan domain.RunID, 2), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	req := swarmReq()
	r.Detach = mainOnly
	if _, _, err := collect(t, turn(context.Background(), r, req)); err != nil {
		t.Fatal(err)
	}
	id := <-started
	step := domain.AgentID(string(id) + "/survey")
	if !r.MaySpawn("main") || r.MaySpawn(step) || r.MaySpawn("ghost/survey") {
		t.Fatal("at nesting 0 only the main agent may spawn")
	}
	nested := swarmReq()
	nested.Caller = step
	if _, err := r.Spawn(context.Background(), nested); !errors.Is(err, ErrNesting) {
		t.Fatalf("err = %v, want ErrNesting", err)
	}
	r.Nesting = 1
	if !r.MaySpawn(step) {
		t.Fatal("nesting 1 lets a first-level step agent spawn")
	}
	close(release)
	for _, run := range r.Runs.Live() {
		<-run.Done()
	}
}

// TestRunLimit: past swarm.max_runs a spawn fails with ErrLimit instead
// of queueing.
func TestRunLimit(t *testing.T) {
	started, release := make(chan domain.RunID, 3), make(chan struct{})
	r, _ := newRouter(t, nil, gatedRun(started, release))
	r.AskFirst = false
	req := swarmReq()
	r.Detach = mainOnly
	for range r.Runs.Max() {
		if _, _, err := collect(t, turn(context.Background(), r, req)); err != nil {
			t.Fatal(err)
		}
		<-started
	}
	if _, _, err := collect(t, turn(context.Background(), r, req)); !errors.Is(err, runs.ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	close(release)
	for _, run := range r.Runs.Live() {
		<-run.Done()
	}
}
