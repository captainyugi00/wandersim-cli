package resilience

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// step is one scripted event of a fake attempt.
type step struct {
	chunk domain.Chunk
	err   error
	hang  bool          // block until the attempt is cancelled
	wait  time.Duration // real delay before this step
}

func text(s string) step  { return step{chunk: domain.TextDelta{Text: s}} }
func think(s string) step { return step{chunk: domain.ThinkingDelta{Text: s}} }
func fail(err error) step { return step{err: err} }
func done() step          { return step{chunk: domain.DoneChunk{Reason: domain.StopEnd}} }
func usage(n int64) step  { return step{chunk: domain.UsageChunk{Usage: domain.Usage{OutputTokens: n}}} }

func status(code int) error { return &ports.StatusError{Status: code, Msg: http.StatusText(code)} }

func dropped() error {
	return &ports.TransportError{Kind: ports.TransportExited, Msg: "connection lost"}
}
func hang() step                         { return step{hang: true} }
func after(d time.Duration, s step) step { s.wait = d; return s }

// fake plays one script per attempt and records every request.
type fake struct {
	mu       sync.Mutex
	attempts [][]step
	reqs     []domain.Request
	models   []error
}

func (f *fake) Models(context.Context) ([]domain.Model, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.models) > 0 {
		err := f.models[0]
		f.models = f.models[1:]
		return nil, err
	}
	return []domain.Model{{ID: "m"}}, nil
}

func (f *fake) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	f.mu.Lock()
	script := f.attempts[min(len(f.reqs), len(f.attempts)-1)]
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	return func(yield func(domain.Chunk, error) bool) {
		for _, s := range script {
			if s.wait > 0 {
				t := time.NewTimer(s.wait)
				select {
				case <-ctx.Done():
					t.Stop()
					yield(nil, ctx.Err())
					return
				case <-t.C:
				}
			}
			switch {
			case s.hang:
				<-ctx.Done()
				yield(nil, ctx.Err())
				return
			case s.err != nil:
				yield(nil, s.err)
				return
			case !yield(s.chunk, nil):
				return
			}
		}
	}
}

// fakeTime is a manual clock whose Sleep advances it.
type fakeTime struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeTime) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeTime) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func testConfig() config.Retry {
	return config.Retry{
		Attempts: 4, BaseDelay: config.Duration(100 * time.Millisecond), MaxDelay: config.Duration(time.Second),
		MaxElapsed: config.Duration(30 * time.Second), FirstByteTimeout: config.Duration(time.Second),
		StallTimeout: config.Duration(time.Second), OverlapWindow: 64, MinOverlap: 4,
	}
}

func wrap(f *fake, cfg config.Retry) (*Provider, *fakeTime) {
	clock := &fakeTime{now: time.Unix(0, 0)}
	// Jitter returns its ceiling so delays are predictable.
	deps := Deps{Clock: clock, Sleep: clock.Sleep, Jitter: func(c time.Duration) time.Duration { return c }}
	return Wrap(f, cfg, deps), clock
}

// result is a drained stream.
type result struct {
	text, thinking string
	reconnects     []domain.Reconnecting
	resumes        []domain.Resumed
	done           *domain.DoneChunk
	usage          domain.Usage
	err            error
}

func drain(p *Provider, req domain.Request) result {
	var r result
	var b, th strings.Builder
	for c, err := range p.Stream(context.Background(), req) {
		if err != nil {
			r.err = err
			break
		}
		switch c := c.(type) {
		case domain.TextDelta:
			b.WriteString(c.Text)
		case domain.ThinkingDelta:
			th.WriteString(c.Text)
		case domain.Reconnecting:
			r.reconnects = append(r.reconnects, c)
		case domain.Resumed:
			r.resumes = append(r.resumes, c)
		case domain.UsageChunk:
			r.usage = r.usage.Add(c.Usage)
		case domain.DoneChunk:
			r.done = &c
		}
	}
	r.text, r.thinking = b.String(), th.String()
	return r
}

var ask = domain.Request{Messages: []domain.Message{{Role: domain.RoleUser, Text: "go"}}}

func TestHappyPathPassesThrough(t *testing.T) {
	f := &fake{attempts: [][]step{{think("hmm"), text("Hello"), text(" world"), usage(2), done()}}}
	p, clock := wrap(f, testConfig())
	r := drain(p, ask)
	if r.err != nil || r.text != "Hello world" || r.thinking != "hmm" || r.done == nil || r.usage.OutputTokens != 2 {
		t.Fatalf("%+v", r)
	}
	if len(f.reqs) != 1 || len(clock.sleeps) != 0 || len(r.reconnects) != 0 {
		t.Fatalf("unexpected retry: reqs=%d sleeps=%v", len(f.reqs), clock.sleeps)
	}
}

func TestDroppedMidStreamResumesSeamlessly(t *testing.T) {
	tests := []struct {
		name     string
		resumed  []step
		overlap  int
		wantText string
	}{
		{"clean continuation", []step{text("rld, again."), done()}, 0, "Hello world, again."},
		{"replays the tail", []step{text("llo wo"), text("rld, again."), done()}, 6, "Hello world, again."},
		{"replays everything", []step{text("Hello wo"), text("rld, again."), done()}, 8, "Hello world, again."},
		{"short coincidence kept", []step{text("o"), text("w is it"), done()}, 0, "Hello woow is it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{attempts: [][]step{{think("plan"), text("Hello "), text("wo"), fail(dropped())}, tt.resumed}}
			p, _ := wrap(f, testConfig())
			r := drain(p, ask)
			if r.err != nil || r.text != tt.wantText || r.done == nil {
				t.Fatalf("text %q err %v", r.text, r.err)
			}
			if len(r.reconnects) != 1 || r.reconnects[0].Attempt != 2 || r.reconnects[0].Max != 4 {
				t.Fatalf("reconnects %+v", r.reconnects)
			}
			if len(r.resumes) != 1 || r.resumes[0].Overlap != tt.overlap {
				t.Fatalf("resumes %+v, want overlap %d", r.resumes, tt.overlap)
			}
			last := f.reqs[1].Messages[len(f.reqs[1].Messages)-1]
			if last.Role != domain.RoleAssistant || last.Text != "Hello wo" || last.Thinking != "plan" {
				t.Fatalf("resume request must continue the partial answer, got %+v", last)
			}
			if len(f.reqs[0].Messages) != 1 {
				t.Fatal("resume must not mutate the caller's messages")
			}
		})
	}
}

func TestResumedAttemptDropsFreshThinking(t *testing.T) {
	f := &fake{attempts: [][]step{
		{text("Partial"), fail(dropped())},
		{think("new reasoning"), text(" answer"), done()},
	}}
	p, _ := wrap(f, testConfig())
	r := drain(p, ask)
	if r.text != "Partial answer" || r.thinking != "" {
		t.Fatalf("%+v", r)
	}
}

func TestRestartBeforeTextTrimsReplayedThinking(t *testing.T) {
	f := &fake{attempts: [][]step{
		{think("first I will "), fail(status(http.StatusBadGateway))},
		{think("first I will "), think("read the code"), text("Done."), done()},
	}}
	p, _ := wrap(f, testConfig())
	r := drain(p, ask)
	if r.thinking != "first I will read the code" || r.text != "Done." {
		t.Fatalf("%+v", r)
	}
	if last := f.reqs[1].Messages[len(f.reqs[1].Messages)-1]; last.Role != domain.RoleUser {
		t.Fatal("restart without text must resend the original request")
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	limited := &ports.StatusError{Status: http.StatusTooManyRequests, RetryAfter: 2 * time.Second}
	f := &fake{attempts: [][]step{{fail(limited)}, {text("ok"), done()}}}
	p, clock := wrap(f, testConfig())
	r := drain(p, ask)
	if r.err != nil || r.text != "ok" {
		t.Fatalf("%+v", r)
	}
	if len(clock.sleeps) != 1 || clock.sleeps[0] != 2*time.Second || r.reconnects[0].Delay != 2*time.Second {
		t.Fatalf("sleeps %v, want [2s]", clock.sleeps)
	}
}

func TestServiceUnavailableBursts(t *testing.T) {
	burst := []step{fail(status(http.StatusServiceUnavailable))}
	t.Run("recovers within budget", func(t *testing.T) {
		f := &fake{attempts: [][]step{burst, burst, burst, {text("finally"), done()}}}
		p, clock := wrap(f, testConfig())
		r := drain(p, ask)
		if r.err != nil || r.text != "finally" || len(r.reconnects) != 3 {
			t.Fatalf("%+v", r)
		}
		want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}
		for i, d := range want {
			if clock.sleeps[i] != d {
				t.Fatalf("backoff %v, want %v", clock.sleeps, want)
			}
		}
	})
	t.Run("gives up quietly with the cause", func(t *testing.T) {
		f := &fake{attempts: [][]step{burst}}
		p, _ := wrap(f, testConfig())
		r := drain(p, ask)
		var gave *GaveUpError
		var se *ports.StatusError
		if !errors.As(r.err, &gave) || gave.Attempts != 4 || !errors.As(r.err, &se) || se.Status != http.StatusServiceUnavailable {
			t.Fatalf("err = %v", r.err)
		}
		if len(f.reqs) != 4 {
			t.Fatalf("attempts = %d", len(f.reqs))
		}
	})
}

func TestNonRetryableFailsAtOnce(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusNotFound} {
		f := &fake{attempts: [][]step{{fail(status(code))}}}
		p, _ := wrap(f, testConfig())
		r := drain(p, ask)
		var se *ports.StatusError
		if !errors.As(r.err, &se) || se.Status != code || len(f.reqs) != 1 || len(r.reconnects) != 0 {
			t.Fatalf("%d: err %v after %d attempts", code, r.err, len(f.reqs))
		}
	}
}

func TestMaxElapsedStopsRetrying(t *testing.T) {
	cfg := testConfig()
	cfg.MaxElapsed = config.Duration(250 * time.Millisecond)
	burst := []step{fail(status(http.StatusBadGateway))}
	f := &fake{attempts: [][]step{burst}}
	p, clock := wrap(f, cfg)
	r := drain(p, ask)
	var gave *GaveUpError
	// 100ms, then 200ms cut to the 150ms left: the last try lands on the
	// budget, and the one after it would pass it.
	want := []time.Duration{100 * time.Millisecond, 150 * time.Millisecond}
	if !errors.As(r.err, &gave) || gave.Attempts != 3 || gave.Elapsed != 250*time.Millisecond || !slices.Equal(clock.sleeps, want) {
		t.Fatalf("err %v sleeps %v", r.err, clock.sleeps)
	}
}

// TestOutageIsRiddenOutByTime: with no attempt cap, a long burst of 502s
// is retried until it ends, as long as it fits retry.max_elapsed.
func TestOutageIsRiddenOutByTime(t *testing.T) {
	cfg := testConfig()
	cfg.Attempts = 0
	cfg.MaxElapsed = config.Duration(3 * time.Minute)
	script := make([][]step, 0, 31)
	for range 30 {
		script = append(script, []step{fail(&domain.APIError{Status: http.StatusBadGateway, Code: domain.APIUpstreamUnavailable})})
	}
	script = append(script, []step{text("back"), done()})
	f := &fake{attempts: script}
	p, clock := wrap(f, cfg)
	r := drain(p, ask)
	if r.err != nil || r.text != "back" || len(f.reqs) != 31 {
		t.Fatalf("err %v text %q after %d tries", r.err, r.text, len(f.reqs))
	}
	if got := clock.Now().Sub(time.Unix(0, 0)); got > 3*time.Minute {
		t.Fatalf("took %v", got)
	}
	last := r.reconnects[len(r.reconnects)-1]
	if !last.Upstream || last.Max != 0 || last.Attempt != 31 {
		t.Fatalf("notice %+v should name an upstream outage with no attempt cap", last)
	}
}

// TestOutageLongerThanTheBudgetGivesUp: a 502 storm past
// retry.max_elapsed fails with a GaveUpError that keeps the 502.
func TestOutageLongerThanTheBudgetGivesUp(t *testing.T) {
	cfg := testConfig()
	cfg.Attempts = 0
	cfg.MaxElapsed = config.Duration(10 * time.Second)
	f := &fake{attempts: [][]step{{fail(&domain.APIError{Status: http.StatusBadGateway, Code: domain.APIUpstreamUnavailable})}}}
	p, clock := wrap(f, cfg)
	r := drain(p, ask)
	var gave *GaveUpError
	var api *domain.APIError
	if !errors.As(r.err, &gave) || !errors.As(r.err, &api) || api.Code != domain.APIUpstreamUnavailable || !ports.IsOverloaded(r.err) {
		t.Fatalf("err %v", r.err)
	}
	if got := clock.Now().Sub(time.Unix(0, 0)); got != 10*time.Second || gave.Elapsed != 10*time.Second {
		t.Fatalf("gave up at %v (elapsed %v), want the 10s budget", got, gave.Elapsed)
	}
}

// TestRetryAfterPastTheBudgetGivesUp: waiting less than the upstream
// asked is pointless, so a Retry-After past the budget ends the call.
func TestRetryAfterPastTheBudgetGivesUp(t *testing.T) {
	cfg := testConfig()
	cfg.MaxElapsed = config.Duration(5 * time.Second)
	f := &fake{attempts: [][]step{{fail(&ports.StatusError{Status: http.StatusTooManyRequests, RetryAfter: time.Minute})}}}
	p, clock := wrap(f, cfg)
	r := drain(p, ask)
	var gave *GaveUpError
	if !errors.As(r.err, &gave) || len(f.reqs) != 1 || len(clock.sleeps) != 0 {
		t.Fatalf("err %v after %d tries", r.err, len(f.reqs))
	}
}

// TestAPIErrorsThatNeverPassFailAtOnce: the API's own 400-404 replies
// are not retried.
func TestAPIErrorsThatNeverPassFailAtOnce(t *testing.T) {
	refusals := []*domain.APIError{
		{Status: http.StatusBadRequest, Code: domain.APIInvalidRequest},
		{Status: http.StatusUnauthorized, Code: domain.APIInvalidKey},
		{Status: http.StatusPaymentRequired, Code: domain.APIInsufficientBalance},
		{Status: http.StatusForbidden, Code: domain.APIAccountSuspended},
		{Status: http.StatusNotFound, Code: domain.APIModelNotFound},
	}
	for _, e := range refusals {
		f := &fake{attempts: [][]step{{fail(e)}}}
		p, _ := wrap(f, testConfig())
		r := drain(p, ask)
		if !errors.Is(r.err, e) || len(f.reqs) != 1 || len(r.reconnects) != 0 {
			t.Fatalf("%d: err %v after %d attempts", e.Status, r.err, len(f.reqs))
		}
	}
}

// TestGateHearsEachOutcome: every try's release learns how it ended, so
// the account gate can adapt.
func TestGateHearsEachOutcome(t *testing.T) {
	f := &fake{attempts: [][]step{{fail(status(http.StatusBadGateway))}, {text("ok"), done()}}}
	p, _ := wrap(f, testConfig())
	var mu sync.Mutex
	var outcomes []error
	p.deps.Gate = func(context.Context) (func(error), error) {
		return func(err error) {
			mu.Lock()
			outcomes = append(outcomes, err)
			mu.Unlock()
		}, nil
	}
	if r := drain(p, ask); r.err != nil {
		t.Fatal(r.err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(outcomes) != 2 || !ports.IsOverloaded(outcomes[0]) || outcomes[1] != nil {
		t.Fatalf("outcomes %v", outcomes)
	}
}

// TestCancelCauseReachesTheCaller: a call cancelled while backing off
// returns why it was cancelled, not a bare "context canceled".
func TestCancelCauseReachesTheCaller(t *testing.T) {
	why := errors.New("cancelled by the user")
	ctx, cancel := context.WithCancelCause(context.Background())
	f := &fake{attempts: [][]step{{fail(status(http.StatusBadGateway))}}}
	p := Wrap(f, testConfig(), Deps{
		Clock: ports.SystemClock{}, Jitter: func(c time.Duration) time.Duration { return c },
		Sleep: func(ctx context.Context, d time.Duration) error {
			cancel(why)
			return sleep(ctx, d)
		},
	})
	var err error
	for _, e := range p.Stream(ctx, ask) {
		if e != nil {
			err = e
		}
	}
	if !errors.Is(err, why) {
		t.Fatalf("err %v, want the cause", err)
	}
}

func TestSlowFirstByteIsRetried(t *testing.T) {
	cfg := testConfig()
	cfg.FirstByteTimeout = config.Duration(20 * time.Millisecond)
	f := &fake{attempts: [][]step{{hang()}, {text("fast"), done()}}}
	p, _ := wrap(f, cfg)
	r := drain(p, ask)
	if r.err != nil || r.text != "fast" || len(r.reconnects) != 1 || r.reconnects[0].Reason != ErrStalled.Error() {
		t.Fatalf("%+v", r)
	}
}

func TestStallMidStreamResumes(t *testing.T) {
	cfg := testConfig()
	cfg.StallTimeout = config.Duration(20 * time.Millisecond)
	f := &fake{attempts: [][]step{{text("half "), hang()}, {text("whole"), done()}}}
	p, _ := wrap(f, cfg)
	r := drain(p, ask)
	if r.err != nil || r.text != "half whole" {
		t.Fatalf("%+v", r)
	}
}

func TestSlowButSteadyIsNotAStall(t *testing.T) {
	cfg := testConfig()
	cfg.StallTimeout = config.Duration(50 * time.Millisecond)
	f := &fake{attempts: [][]step{{text("a"), after(20*time.Millisecond, text("b")), after(20*time.Millisecond, text("c")), done()}}}
	p, _ := wrap(f, cfg)
	if r := drain(p, ask); r.text != "abc" || len(r.reconnects) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestTruncatedStreamIsRetried(t *testing.T) {
	f := &fake{attempts: [][]step{{text("cut")}, {text(" off"), done()}}}
	p, _ := wrap(f, testConfig())
	if r := drain(p, ask); r.text != "cut off" || r.reconnects[0].Reason != ErrTruncated.Error() {
		t.Fatalf("%+v", r)
	}
}

func TestFailureAfterToolCallEndsTurn(t *testing.T) {
	call := step{chunk: domain.ToolCallChunk{Call: domain.ToolCall{ID: "c1", Name: "read_file"}}}
	f := &fake{attempts: [][]step{{text("reading"), call, fail(dropped())}}}
	p, _ := wrap(f, testConfig())
	r := drain(p, ask)
	if r.err != nil || r.done == nil || r.done.Reason != domain.StopToolUse || len(f.reqs) != 1 {
		t.Fatalf("%+v reqs=%d", r, len(f.reqs))
	}
}

func TestCancelDuringBackoff(t *testing.T) {
	f := &fake{attempts: [][]step{{fail(dropped())}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := Wrap(f, testConfig(), Deps{
		Clock:  ports.SystemClock{},
		Sleep:  func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() },
		Jitter: func(c time.Duration) time.Duration { return c },
	})
	var last error
	for _, err := range p.Stream(ctx, ask) {
		last = err
	}
	if !errors.Is(last, context.Canceled) || len(f.reqs) != 1 {
		t.Fatalf("err %v reqs %d", last, len(f.reqs))
	}
}

func TestConsumerBreakStops(t *testing.T) {
	f := &fake{attempts: [][]step{{text("a"), text("b"), text("c"), done()}}}
	p, _ := wrap(f, testConfig())
	n := 0
	for _, err := range p.Stream(context.Background(), ask) {
		if err != nil {
			t.Fatal(err)
		}
		if n++; n == 2 {
			break
		}
	}
	if n != 2 {
		t.Fatal(n)
	}
}

func TestModelsRetries(t *testing.T) {
	f := &fake{models: []error{status(http.StatusBadGateway), status(http.StatusServiceUnavailable)}}
	p, clock := wrap(f, testConfig())
	ms, err := p.Models(context.Background())
	if err != nil || len(ms) != 1 || len(clock.sleeps) != 2 {
		t.Fatalf("%v %v %v", ms, err, clock.sleeps)
	}
	f = &fake{models: []error{status(http.StatusUnauthorized)}}
	p, _ = wrap(f, testConfig())
	if _, err := p.Models(context.Background()); !errors.As(err, new(*ports.StatusError)) {
		t.Fatalf("err = %v", err)
	}
}

func TestBackoffCeiling(t *testing.T) {
	pol := policy{cfg: testConfig()}
	want := []time.Duration{100, 200, 400, 800, 1000, 1000}
	for i, w := range want {
		if got := pol.ceiling(i + 1); got != w*time.Millisecond {
			t.Errorf("attempt %d: %v, want %v", i+1, got, w*time.Millisecond)
		}
	}
	if got := pol.ceiling(1000); got != time.Second {
		t.Fatalf("large attempt must not overflow: %v", got)
	}
}

func TestOverlapGuard(t *testing.T) {
	tests := []struct {
		name    string
		emitted string
		deltas  []string
		want    string
		dropped int
	}{
		{"no overlap streams at once", "abcdefgh", []string{"XYZ"}, "XYZ", 0},
		{"exact tail repeat", "abcdefgh", []string{"efgh", "ij"}, "ij", 4},
		{"repeat split across deltas", "abcdefgh", []string{"ef", "g", "hij"}, "ij", 4},
		{"longest repeat wins", "abababab", []string{"ababababX"}, "X", 8},
		{"below minimum kept", "abcdefgh", []string{"ghi"}, "ghi", 0},
		{"stream ends inside a repeat", "abcdefgh", []string{"efg"}, "efg", 0},
		{"tail shorter than minimum disarms", "ab", []string{"ab"}, "ab", 0},
		{"multibyte runes", "héllo wörld", []string{"wörld!"}, "!", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var g overlapGuard
			g.arm(tt.emitted, 64, 4)
			var out strings.Builder
			for _, d := range tt.deltas {
				out.WriteString(g.feed(d))
			}
			out.WriteString(g.flush())
			if out.String() != tt.want || g.dropped != tt.dropped {
				t.Fatalf("got %q (dropped %d), want %q (dropped %d)", out.String(), g.dropped, tt.want, tt.dropped)
			}
		})
	}
}

func TestOverlapWindowBoundsComparison(t *testing.T) {
	var g overlapGuard
	g.arm(strings.Repeat("x", 100)+"tail", 8, 4)
	if len(g.tail) != 8 {
		t.Fatalf("tail = %d runes", len(g.tail))
	}
}

func TestUpstreamErrorContract(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if d := ports.ParseRetryAfter("3", now); d != 3*time.Second {
		t.Fatal(d)
	}
	if d := ports.ParseRetryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now); d != 5*time.Second {
		t.Fatal(d)
	}
	for _, v := range []string{"", "-1", "soon", now.Add(-time.Hour).Format(http.TimeFormat)} {
		if d := ports.ParseRetryAfter(v, now); d != 0 {
			t.Fatalf("%q → %v", v, d)
		}
	}
	retry := map[int]bool{400: false, 401: false, 402: false, 403: false, 404: false, 408: true, 429: true, 500: true, 502: true, 503: true}
	for code, want := range retry {
		if got := ports.IsRetryable(status(code)); got != want {
			t.Errorf("%d retryable = %v", code, got)
		}
	}
	if !ports.IsRetryable(dropped()) || ports.IsRetryable(&ports.TransportError{Kind: ports.TransportTLS}) {
		t.Fatal("transport errors must follow their kind")
	}
	if ports.IsRetryable(errors.New("plain")) || ports.IsRetryable(context.Canceled) {
		t.Fatal("unknown errors are not retryable")
	}
}

// BenchmarkPerToken measures what the wrapper adds to each streamed
// token: compare the direct and wrapped sub-benchmarks' ns/token.
func BenchmarkPerToken(b *testing.B) {
	const tokens = 1000
	script := make([]step, 0, tokens+1)
	for range tokens {
		script = append(script, text("tok "))
	}
	script = append(script, done())
	direct := &fake{attempts: [][]step{script}}
	wrapped := Wrap(&fake{attempts: [][]step{script}}, testConfig(), SystemDeps())
	for _, bc := range []struct {
		name string
		p    ports.Provider
	}{{"direct", direct}, {"wrapped", wrapped}} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, err := range bc.p.Stream(context.Background(), ask) {
					if err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*tokens), "ns/token")
		})
	}
}
