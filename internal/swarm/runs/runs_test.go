package runs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(10, 0) }

type ids struct{ n atomic.Int64 }

func (i *ids) NewID() string { return "run" + strconv.FormatInt(i.n.Add(1), 10) }

// sink records events.
type sink struct {
	mu sync.Mutex
	es []domain.Event
}

func (s *sink) Publish(e domain.Event) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.es = append(s.es, e)
	return 1
}

func (s *sink) statuses(run domain.RunID) []domain.RunStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.RunStatus
	for _, e := range s.es {
		if c, ok := e.(domain.RunChanged); ok && c.Run == run {
			out = append(out, c.Status)
		}
	}
	return out
}

func labels(t *testing.T) Labels {
	t.Helper()
	l, err := LoadLabels(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func newManager(t *testing.T, limit int, bus Publisher) *Manager {
	t.Helper()
	m := New(Options{Max: limit, Events: bus, Clock: clock{}, IDs: &ids{}, Labels: labels(t)})
	t.Cleanup(m.Close)
	return m
}

func TestLabel(t *testing.T) {
	l := labels(t)
	for in, want := range map[string]string{
		"Please refactor the config package, then fix the tests": "refactor config package fix",
		"the a an":                 l.Fallback,
		"":                         l.Fallback,
		"Fix bug #42 in parser.go": "fix bug 42 parser.go",
		"supercalifragilisticexpialidocious-and-even-longer-words here": "supercalifragilisticexpialidocio",
	} {
		if got := l.Label(in); got != want {
			t.Errorf("Label(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPhases: a run is announced planning, then running at its plan,
// verifying while every active agent checks, and done at the end.
func TestPhases(t *testing.T) {
	bus := &sink{}
	m := newManager(t, 1, bus)
	agent := domain.AgentID("a")
	run, err := m.Start(context.Background(), "s1", "fix the parser", nil, func(_ context.Context, id domain.RunID, ev Publisher) (string, error) {
		meta := domain.Meta{Run: id, Agent: agent}
		ev.Publish(domain.PlanReady{Meta: domain.Meta{Run: id}})
		ev.Publish(domain.AgentStatusChanged{Meta: meta, Status: domain.AgentWorking})
		ev.Publish(domain.AgentStatusChanged{Meta: meta, Status: domain.AgentVerifying})
		ev.Publish(domain.AgentStatusChanged{Meta: meta, Status: domain.AgentDone})
		return "all good", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.Label != "fix parser" {
		t.Fatalf("label %q", run.Label)
	}
	summary, err := run.Result()
	if err != nil || summary != "all good" {
		t.Fatalf("result %q %v", summary, err)
	}
	want := []domain.RunStatus{domain.RunPlanning, domain.RunRunning, domain.RunVerifying, domain.RunRunning, domain.RunDone}
	if got := bus.statuses(run.ID); !equal(got, want) {
		t.Fatalf("statuses %v, want %v", got, want)
	}
	if len(m.Live()) != 0 {
		t.Fatal("an ended run must leave the live list")
	}
}

func equal(a, b []domain.RunStatus) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestConcurrentRunsAndLimit: runs go side by side up to Max, each
// event attributed to its run; one more fails with ErrLimit; a failed
// run and a cancelled one end with their status; Close joins the rest.
func TestConcurrentRunsAndLimit(t *testing.T) {
	bus := &sink{}
	m := newManager(t, 3, bus)
	gate := make(chan struct{})
	block := func(ctx context.Context, id domain.RunID, ev Publisher) (string, error) {
		ev.Publish(domain.PlanReady{Meta: domain.Meta{Run: id}})
		select {
		case <-gate:
			return "", errors.New("layer failed")
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	started := make([]*Run, 0, 3)
	for range 3 {
		r, err := m.Start(context.Background(), "s1", "fix the parser", nil, block)
		if err != nil {
			t.Fatal(err)
		}
		started = append(started, r)
	}
	if started[1].Label != "fix parser #2" || started[2].Label != "fix parser #3" {
		t.Fatalf("labels %q %q", started[1].Label, started[2].Label)
	}
	if _, err := m.Start(context.Background(), "s1", "more", nil, block); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	started[0].Cancel()
	<-started[0].Done()
	if s := started[0].Status(); s != domain.RunCancelled {
		t.Fatalf("cancelled run is %s", s)
	}
	// Its slot is free again.
	extra, err := m.Start(context.Background(), "s1", "more", nil, block)
	if err != nil {
		t.Fatal(err)
	}
	close(gate)
	for _, r := range []*Run{started[1], started[2], extra} {
		<-r.Done()
		if s := r.Status(); s != domain.RunFailed {
			t.Fatalf("run %s is %s", r.ID, s)
		}
	}
	bus.mu.Lock()
	defer bus.mu.Unlock()
	for _, e := range bus.es {
		if e.EventMeta().Run == "" {
			t.Fatalf("event %T without its run", e)
		}
	}
}

// TestCloseCancelsRuns: Close cancels live runs and waits for them, and
// refuses new ones after.
// TestEndStatuses: a run's error decides how it ended; a cancelled run
// keeps its cause.
func TestEndStatuses(t *testing.T) {
	m := newManager(t, 4, nil)
	for _, tt := range []struct {
		err    error
		cancel error
		want   domain.RunStatus
	}{
		{nil, nil, domain.RunDone},
		{fmt.Errorf("%w: 1 of 3 steps failed", domain.ErrPartial), nil, domain.RunPartial},
		{errors.New("boom"), nil, domain.RunFailed},
		{nil, domain.ErrTurnEnded, domain.RunCancelled},
	} {
		r, err := m.Start(context.Background(), "s1", "fix", nil, func(ctx context.Context, _ domain.RunID, _ Publisher) (string, error) {
			if tt.cancel != nil {
				<-ctx.Done()
				return "", ctx.Err()
			}
			return "", tt.err
		})
		if err != nil {
			t.Fatal(err)
		}
		if tt.cancel != nil {
			r.CancelWith(tt.cancel)
		}
		_, err = r.Result()
		if r.Status() != tt.want {
			t.Fatalf("%v: status %s, want %s", tt.err, r.Status(), tt.want)
		}
		if tt.cancel != nil && !errors.Is(err, tt.cancel) {
			t.Fatalf("cancelled run err %v, want its cause", err)
		}
	}
}

func TestCloseCancelsRuns(t *testing.T) {
	m := New(Options{Max: 2, Clock: clock{}, IDs: &ids{}, Labels: labels(t)})
	progress := &sink{}
	r, err := m.Start(context.Background(), "s1", "fix", progress, func(ctx context.Context, _ domain.RunID, _ Publisher) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	if r.Status() != domain.RunCancelled {
		t.Fatalf("status %s", r.Status())
	}
	if got := progress.statuses(r.ID); len(got) != 2 {
		t.Fatalf("progress saw %v", got)
	}
	if _, err := r.Result(); !errors.Is(err, domain.ErrShutdown) {
		t.Fatalf("a run the shell closed says so: %v", err)
	}
	if _, err := m.Start(context.Background(), "s1", "fix", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}
