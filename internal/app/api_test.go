package app

import (
	"context"
	"errors"
	"io"
	"iter"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/mock"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestDefaultModelIsInTheCatalogue(t *testing.T) {
	models, _, err := mock.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 28 {
		t.Fatalf("catalogue has %d models, want the site's 28", len(models))
	}
	id := config.Defaults().Model.Default
	if !slices.ContainsFunc(models, func(m domain.Model) bool { return m.ID == id }) {
		t.Fatalf("model.default %q is not in the catalogue", id)
	}
	var vision []domain.ModelID
	for _, m := range models {
		if m.Vision {
			vision = append(vision, m.ID)
		}
	}
	if !slices.Equal(vision, []domain.ModelID{"kimi-k3.1-pro-uncensored", "kimi-k3.1-pro"}) {
		t.Fatalf("vision models %v", vision)
	}
}

// slowAPI streams a short answer, holding each response open a moment,
// and records how many were open at once.
type slowAPI struct {
	open, peak atomic.Int64
	calls      atomic.Int64
}

const slowAnswer = "data: {\"choices\":[{\"delta\":{\"content\":\"api\"},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n"

func (s *slowAPI) Do(_ context.Context, _ ports.HTTPRequest) (*ports.HTTPResponse, error) {
	s.calls.Add(1)
	n := s.open.Add(1)
	for p := s.peak.Load(); n > p && !s.peak.CompareAndSwap(p, n); p = s.peak.Load() {
	}
	return &ports.HTTPResponse{Status: http.StatusOK, Header: http.Header{}, Body: &slowBody{
		Reader: strings.NewReader(slowAnswer), done: func() { s.open.Add(-1) },
	}}, nil
}

func (*slowAPI) Close() error { return nil }

type slowBody struct {
	io.Reader
	once  sync.Once
	done  func()
	slept bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if !b.slept {
		b.slept = true
		time.Sleep(2 * time.Millisecond)
	}
	return b.Reader.Read(p)
}

func (b *slowBody) Close() error { b.once.Do(b.done); return nil }

// settableKeys is a key source a test logs in and out of.
type settableKeys struct{ key atomic.Value }

func (k *settableKeys) APIKey(context.Context) (domain.APIKey, error) {
	if s, _ := k.key.Load().(string); s != "" {
		return domain.APIKey(s), nil
	}
	return "", ports.ErrNoAPIKey
}

func streamText(t *testing.T, p ports.Provider) string {
	t.Helper()
	var acc domain.Accumulator
	for c, err := range p.Stream(context.Background(), domain.Request{Model: "glm-5.3-flash", Messages: []domain.Message{{Role: domain.RoleUser, Text: "hi"}}}) {
		if err != nil {
			t.Fatal(err)
		}
		acc.Add(c)
	}
	return acc.Message("", time.Time{}).Text
}

// TestProvidersWiring drives the wired provider stack: without a key
// every call fails with ErrNoAPIKey and sends nothing (the mock never
// stands in); once a key appears the API answers, never more than
// api.max_concurrent requests in flight however many agents stream at
// once. With api.provider mock, the mock answers and the API is never
// called.
func TestProvidersWiring(t *testing.T) {
	cfg := config.Defaults()
	cfg.API.MaxConcurrent = 3
	models, _, err := mock.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	scripted := named("mock")
	api, keys := &slowAPI{}, &settableKeys{}
	p := providers(cfg, models, scripted, api, keys, upstream.NewGate(cfg.API.MaxConcurrent))

	for _, err := range p.Stream(context.Background(), domain.Request{Model: "glm-5.3-flash"}) {
		if !errors.Is(err, ports.ErrNoAPIKey) {
			t.Fatalf("without a key: %v, want ErrNoAPIKey", err)
		}
	}
	if api.calls.Load() != 0 {
		t.Fatalf("without a key: %d API calls", api.calls.Load())
	}
	explicit := cfg
	explicit.API.Provider = domain.ProviderMock
	if got := streamText(t, providers(explicit, models, scripted, api, keys, upstream.NewGate(1))); got != "mock" || api.calls.Load() != 0 {
		t.Fatalf("explicit mock: %q, %d API calls", got, api.calls.Load())
	}
	keys.key.Store("ws_logged_in_mid_session")
	if got := streamText(t, p); got != "api" {
		t.Fatalf("with a key: %q", got)
	}

	const agents = 40
	var wg sync.WaitGroup
	for range agents {
		wg.Go(func() {
			if got := streamText(t, p); got != "api" {
				t.Errorf("got %q", got)
			}
		})
	}
	wg.Wait()
	if peak := api.peak.Load(); peak > int64(cfg.API.MaxConcurrent) {
		t.Fatalf("%d requests in flight, limit %d", peak, cfg.API.MaxConcurrent)
	}
	if api.open.Load() != 0 {
		t.Fatalf("%d bodies left open", api.open.Load())
	}
}

// named is a provider that answers with its name.
type named string

func (n named) Models(context.Context) ([]domain.Model, error) { return nil, nil }

func (n named) Stream(context.Context, domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		if yield(domain.TextDelta{Text: string(n)}, nil) {
			yield(domain.DoneChunk{}, nil)
		}
	}
}
