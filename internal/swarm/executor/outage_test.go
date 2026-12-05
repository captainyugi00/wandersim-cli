package executor

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/resilience"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
)

// forever is a burst that never ends.
const forever = -1

// flaky is a fake model API: each step's calls fail with its error for
// a burst of calls, then answer.
type flaky struct {
	mu    sync.Mutex
	burst map[domain.StepID]int
	err   map[domain.StepID]error
	calls map[domain.StepID]int
}

func newFlaky() *flaky {
	return &flaky{burst: map[domain.StepID]int{}, err: map[domain.StepID]error{}, calls: map[domain.StepID]int{}}
}

func badGateway() error {
	return &domain.APIError{
		Status: http.StatusBadGateway, Code: domain.APIUpstreamUnavailable, Message: "The model server could not be reached.",
	}
}

// stream is one call of step's agent.
func (f *flaky) stream(step domain.StepID) iter.Seq2[domain.Chunk, error] {
	f.mu.Lock()
	f.calls[step]++
	n, burst := f.calls[step], f.burst[step]
	failure := f.err[step]
	f.mu.Unlock()
	return func(yield func(domain.Chunk, error) bool) {
		if failure == nil {
			failure = badGateway()
		}
		if burst == forever || n <= burst {
			yield(nil, failure)
			return
		}
		if yield(domain.TextDelta{Text: "did " + string(step)}, nil) {
			yield(domain.DoneChunk{Reason: domain.StopEnd}, nil)
		}
	}
}

func (f *flaky) callsOf(step domain.StepID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[step]
}

// stepProvider routes a provider's calls to one step's script.
type stepProvider struct {
	f    *flaky
	step domain.StepID
}

func (p stepProvider) Models(context.Context) ([]domain.Model, error) { return nil, nil }

func (p stepProvider) Stream(context.Context, domain.Request) iter.Seq2[domain.Chunk, error] {
	return p.f.stream(p.step)
}

// apiWorld spawns agents whose turns go through the retry middleware to
// the flaky API; verification always passes.
type apiWorld struct {
	f   *flaky
	cfg config.Retry
}

func (w apiWorld) Spawn(_ context.Context, _ domain.AgentID, s plan.Step, _ string) (Agent, error) {
	return &apiAgent{p: resilience.Wrap(stepProvider{f: w.f, step: s.ID}, w.cfg, resilience.SystemDeps())}, nil
}

type apiAgent struct{ p *resilience.Provider }

func (a *apiAgent) Work(ctx context.Context, _ string) (string, error) {
	var answer strings.Builder
	for c, err := range a.p.Stream(ctx, domain.Request{Messages: []domain.Message{{Role: domain.RoleUser, Text: "go"}}}) {
		if err != nil {
			return answer.String(), err
		}
		if d, ok := c.(domain.TextDelta); ok {
			answer.WriteString(d.Text)
		}
	}
	return answer.String(), nil
}

func (*apiAgent) Close() {}

// quickRetry rides out about 30ms of outage per call.
func quickRetry() config.Retry {
	return config.Retry{
		BaseDelay: config.Duration(time.Millisecond), MaxDelay: config.Duration(2 * time.Millisecond),
		MaxElapsed: config.Duration(30 * time.Millisecond), FirstByteTimeout: config.Duration(time.Second),
		StallTimeout: config.Duration(time.Second), OverlapWindow: 64, MinOverlap: 4,
	}
}

// outageRig runs plans against f, every verification passing.
func outageRig(t *testing.T, f *flaky, mode config.StepFailure) *Executor {
	t.Helper()
	w := newWorld()
	ex := rig(t, w, nil, 1, 0)
	aw := apiWorld{f: f, cfg: quickRetry()}
	ex.o.Spawner = aw
	ex.o.OnStepFailure = mode
	ex.o.Cooldown = time.Millisecond
	return ex
}

func stepNamed(res Result, id domain.StepID) StepResult {
	for _, l := range res.Layers {
		for _, s := range l.Steps {
			if s.Step.ID == id {
				return s
			}
		}
	}
	return StepResult{}
}

// TestBurstOf502sIsRiddenOut: a burst of 502s shorter than the retry
// budget never reaches the step: it passes on its first turn.
func TestBurstOf502sIsRiddenOut(t *testing.T) {
	f := newFlaky()
	f.burst["a"] = 5
	res, err := outageRig(t, f, config.StepFailureContinue).Run(context.Background(), buildPlan(t, step("a")))
	if err != nil {
		t.Fatal(err)
	}
	if a := stepNamed(res, "a"); a.Err != nil || a.Attempts != 1 || a.Answer != "did a" || f.callsOf("a") != 6 {
		t.Fatalf("step %+v after %d calls", a, f.callsOf("a"))
	}
}

// TestStormLongerThanTheBudget: a 502 storm past retry.max_elapsed and
// the step's own retries fails that step with the upstream named; its
// siblings finish, its dependants are skipped, independent later steps
// run, and the run ends partial with every passing answer.
func TestStormLongerThanTheBudget(t *testing.T) {
	f := newFlaky()
	f.burst["storm"] = forever
	p := buildPlan(t, step("storm"), step("a"), step("b"), step("dep", "storm"), step("indep", "a"))
	res, err := outageRig(t, f, config.StepFailureContinue).Run(context.Background(), p)
	if !errors.Is(err, domain.ErrPartial) {
		t.Fatalf("err %v, want partial", err)
	}
	storm := stepNamed(res, "storm")
	var api *domain.APIError
	if !errors.Is(storm.Err, ErrUpstream) || !errors.As(storm.Err, &api) || api.Status != http.StatusBadGateway {
		t.Fatalf("storm err %v", storm.Err)
	}
	if storm.Attempts != 2 {
		t.Fatalf("storm tried %d times, want the first and one retry", storm.Attempts)
	}
	for _, id := range []domain.StepID{"a", "b", "indep"} {
		if s := stepNamed(res, id); s.Err != nil || s.Answer != "did "+string(id) {
			t.Fatalf("%s: %+v", id, s)
		}
	}
	dep := stepNamed(res, "dep")
	if !errors.Is(dep.Err, ErrSkipped) || !strings.Contains(dep.Err.Error(), "storm") || f.callsOf("dep") != 0 {
		t.Fatalf("dep %v after %d calls", dep.Err, f.callsOf("dep"))
	}
	if got := (&Executor{o: Options{Text: text(t)}}).note(storm.Err); got != "upstream unavailable: 502 upstream_unavailable" {
		t.Fatalf("note %q", got)
	}
}

// TestUpstreamNoteNamesTheModel: when the API error names the model it
// was for, the step's note does too, so an outage of one model is not
// read as the API's (#224).
func TestUpstreamNoteNamesTheModel(t *testing.T) {
	api := &domain.APIError{
		Status: http.StatusBadGateway, Code: domain.APIUpstreamUnavailable, Message: "The model server could not be reached.",
		Model: "some-model",
	}
	err := errors.Join(ErrUpstream, api)
	if got := (&Executor{o: Options{Text: text(t)}}).note(err); got != "upstream unavailable: some-model 502 upstream_unavailable" {
		t.Fatalf("note %q", got)
	}
}

// TestHaltModeStopsTheLayer: with on_step_failure halt, the storm's
// failure cancels its siblings and no later layer starts.
func TestHaltModeStopsTheLayer(t *testing.T) {
	f := newFlaky()
	f.burst["storm"] = forever
	w := newWorld()
	w.block["slow"] = true
	ex := outageRig(t, f, config.StepFailureHalt)
	ex.o.Spawner = mixed{api: ex.o.Spawner, fake: w, fakeSteps: map[domain.StepID]bool{"slow": true}}
	res, err := ex.Run(context.Background(), buildPlan(t, step("storm"), step("slow"), step("next", "slow")))
	if !errors.Is(err, ErrLayerFailed) || !errors.Is(err, ErrUpstream) {
		t.Fatalf("err %v", err)
	}
	if len(res.Layers) != 1 || f.callsOf("next") != 0 {
		t.Fatalf("a later layer ran: %d layers", len(res.Layers))
	}
	if slow := stepNamed(res, "slow"); !errors.Is(slow.Err, ErrHalted) || !errors.Is(slow.Err, domain.ErrStepFailed) {
		t.Fatalf("slow %v", slow.Err)
	}
}

// mixed spawns fakeSteps from fake, the rest from api.
type mixed struct {
	api, fake Spawner
	fakeSteps map[domain.StepID]bool
}

func (m mixed) Spawn(ctx context.Context, id domain.AgentID, s plan.Step, dir string) (Agent, error) {
	if m.fakeSteps[s.ID] {
		return m.fake.Spawn(ctx, id, s, dir)
	}
	return m.api.Spawn(ctx, id, s, dir)
}

// TestRefusedKeyIsNotRetried: a 401 fails the step at once: no retry
// of the call, no retry of the step.
func TestRefusedKeyIsNotRetried(t *testing.T) {
	f := newFlaky()
	f.burst["a"] = forever
	f.err["a"] = &domain.APIError{Status: http.StatusUnauthorized, Code: domain.APIInvalidKey, Message: "bad key"}
	res, err := outageRig(t, f, config.StepFailureContinue).Run(context.Background(), buildPlan(t, step("a")))
	if !errors.Is(err, ErrNothingPassed) {
		t.Fatalf("err %v", err)
	}
	a := stepNamed(res, "a")
	if a.Attempts != 1 || f.callsOf("a") != 1 || errors.Is(a.Err, ErrUpstream) {
		t.Fatalf("step %+v after %d calls", a, f.callsOf("a"))
	}
}

// TestCancelCauseReachesTheSteps: a run cancelled by the user says so
// in its steps' errors, not "context canceled".
func TestCancelCauseReachesTheSteps(t *testing.T) {
	w := newWorld()
	w.block["a"] = true
	ctx, cancel := context.WithCancelCause(context.Background())
	ex := rig(t, w, nil, 1, 0)
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		defer close(done)
		res, err = ex.Run(ctx, buildPlan(t, step("a")))
	}()
	for w.working.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel(domain.ErrInterrupted)
	<-done
	if !errors.Is(err, domain.ErrInterrupted) || err.Error() != "cancelled by the user" {
		t.Fatalf("err %v", err)
	}
	if a := stepNamed(res, "a"); !errors.Is(a.Err, domain.ErrInterrupted) || !errors.Is(a.Err, context.Canceled) {
		t.Fatalf("step err %v", a.Err)
	}
}
