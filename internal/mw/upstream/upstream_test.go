package upstream

import (
	"context"
	"errors"
	"iter"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/liveness"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestGateNeverExceedsItsLimit(t *testing.T) {
	const limit, callers = 3, 64
	g := NewGate(limit)
	var inFlight, peak atomic.Int64
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			release, err := g.Acquire(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			defer release(nil)
			n := inFlight.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			inFlight.Add(-1)
		})
	}
	wg.Wait()
	if p := peak.Load(); p > limit || p < 2 {
		t.Fatalf("peak in flight %d, limit %d", p, limit)
	}
	if g.Peak() > limit || g.InFlight() != 0 || g.Limit() != limit {
		t.Fatalf("gate peak %d in flight %d", g.Peak(), g.InFlight())
	}
}

func TestGateWaitIsCancellable(t *testing.T) {
	g := NewGate(1)
	release, err := g.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := g.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	release(nil)
	release(nil) // idempotent: must not free a second slot
	if g.InFlight() != 0 {
		t.Fatalf("in flight %d", g.InFlight())
	}
	r2, err := g.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r2(nil)
}

// TestWaitingHoldsTheLease: an agent queued for a slot waits on purpose,
// so liveness must not count the wait as silence.
func TestWaitingHoldsTheLease(t *testing.T) {
	tr := liveness.New(liveness.Options{
		Sweep: time.Hour, StaleAfter: time.Hour, ReapAfter: time.Hour, Clock: ports.SystemClock{}, Events: discard{},
	})
	defer tr.Close()
	ctx, lease, err := tr.Register(context.Background(), "s", "a")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Done()
	g := NewGate(1)
	release, err := g.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		r, err := g.Acquire(ctx)
		if err == nil {
			r(nil)
		}
		got <- err
	}()
	held := func() bool { a := tr.Agents(); return len(a) == 1 && a[0].Held }
	deadline := time.Now().Add(5 * time.Second)
	for !held() {
		if time.Now().After(deadline) {
			t.Fatal("a queued agent's lease is not held")
		}
		time.Sleep(time.Millisecond)
	}
	release(nil)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	if held() {
		t.Fatal("the hold outlived the wait")
	}
}

type discard struct{}

func (discard) Publish(domain.Event) int { return 0 }

// keys is a key source whose key can appear and vanish.
type keys struct {
	mu  sync.Mutex
	key domain.APIKey
	err error
}

func (k *keys) set(key domain.APIKey) { k.mu.Lock(); k.key = key; k.mu.Unlock() }

func (k *keys) APIKey(context.Context) (domain.APIKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return "", k.err
	}
	if k.key.Empty() {
		return "", ports.ErrNoAPIKey
	}
	return k.key, nil
}

// named answers every call with its name.
type named string

func (n named) Models(context.Context) ([]domain.Model, error) {
	return []domain.Model{{ID: domain.ModelID(n)}}, nil
}

func (n named) Stream(context.Context, domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if yield(domain.TextDelta{Text: string(n)}, nil) {
			yield(domain.DoneChunk{}, nil)
		}
	}
}

func answer(t *testing.T, p ports.Provider) string {
	t.Helper()
	var out string
	for c, err := range p.Stream(context.Background(), domain.Request{}) {
		if err != nil {
			return "error: " + err.Error()
		}
		if d, ok := c.(domain.TextDelta); ok {
			out += d.Text
		}
	}
	return out
}

// counted is a provider that counts the calls it gets.
type counted struct {
	named
	calls atomic.Int64
}

func (c *counted) Models(ctx context.Context) ([]domain.Model, error) {
	c.calls.Add(1)
	return c.named.Models(ctx)
}

func (c *counted) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	c.calls.Add(1)
	return c.named.Stream(ctx, req)
}

// TestNoKeyFailsLoudly checks the wandersim mode never falls back to the
// mock: without a key every call fails with ErrNoAPIKey and reaches
// neither backend, and a key saved mid-session works from the next call.
func TestNoKeyFailsLoudly(t *testing.T) {
	k := &keys{}
	api, mock := &counted{named: "api"}, &counted{named: "mock"}
	s := NewSwitch(domain.ProviderWandersim, k, api, mock)
	if got := answer(t, s); got != "error: "+ports.ErrNoAPIKey.Error() {
		t.Fatalf("without a key: %s", got)
	}
	if _, err := s.Models(context.Background()); !errors.Is(err, ports.ErrNoAPIKey) {
		t.Fatalf("models without a key: %v", err)
	}
	if err := Ready(context.Background(), domain.ProviderWandersim, k); !errors.Is(err, ports.ErrNoAPIKey) {
		t.Fatalf("ready without a key: %v", err)
	}
	if api.calls.Load() != 0 || mock.calls.Load() != 0 {
		t.Fatalf("no backend may answer without a key: api %d, mock %d", api.calls.Load(), mock.calls.Load())
	}
	k.set("ws_now_logged_in_1234")
	if got := answer(t, s); got != "api" {
		t.Fatalf("after login: %s", got)
	}
	models, err := s.Models(context.Background())
	if err != nil || models[0].ID != "api" {
		t.Fatalf("models %v %v", models, err)
	}
	k.set("")
	if got := answer(t, s); got != "error: "+ports.ErrNoAPIKey.Error() {
		t.Fatalf("after logout: %s", got)
	}
	if mock.calls.Load() != 0 {
		t.Fatal("the mock must never answer in wandersim mode")
	}
}

// TestMockOnlyWhenExplicit checks the mock mode answers with or without
// a key, and never calls the API.
func TestMockOnlyWhenExplicit(t *testing.T) {
	for _, key := range []domain.APIKey{"", "ws_key_present_1234"} {
		k := &keys{}
		k.set(key)
		api := &counted{named: "api"}
		s := NewSwitch(domain.ProviderMock, k, api, named("mock"))
		if got := answer(t, s); got != "mock" || api.calls.Load() != 0 {
			t.Errorf("key %v: %s, %d API calls", key, got, api.calls.Load())
		}
		if err := Ready(context.Background(), domain.ProviderMock, k); err != nil {
			t.Errorf("mock is always ready: %v", err)
		}
	}
}

func TestKeySourceFailureSurfaces(t *testing.T) {
	broken := errors.New("key file unreadable")
	s := NewSwitch(domain.ProviderWandersim, &keys{err: broken}, named("api"), named("mock"))
	if got := answer(t, s); got != "error: "+broken.Error() {
		t.Fatal(got)
	}
	if _, err := s.Models(context.Background()); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}
