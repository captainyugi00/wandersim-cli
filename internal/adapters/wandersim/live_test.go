package wandersim

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/mock"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// The live test calls the real API through the real wreq sidecar. It
// runs only with WANDERSIM_API_IT=1 and a key in WANDERSIM_API_KEY, and
// spends a fraction of a cent on the cheapest model:
//
//	WANDERSIM_API_IT=1 go test -run Live -v ./internal/adapters/wandersim
//
// It never prints the key: only its redacted form can reach a log.
const (
	liveModel     = domain.ModelID("glm-5.3-flash")
	liveMaxTokens = 64
	liveTimeout   = 2 * time.Minute
)

func liveProvider(t *testing.T) *Provider {
	t.Helper()
	if os.Getenv(config.LiveTestEnv) != "1" {
		t.Skip("set " + config.LiveTestEnv + "=1 to call the real API")
	}
	cfg, err := config.Load(config.Env{}) // WANDERSIM_TRANSPORT__PYTHON etc. apply
	if err != nil {
		t.Fatal(err)
	}
	key := domain.APIKey(os.Getenv(cfg.API.KeyEnv))
	if key.Empty() {
		t.Skip(cfg.API.KeyEnv + " is not set")
	}
	dir, err := wreq.Install(sidecar.FS(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := wreq.New(wreq.FromConfig(cfg.Transport, dir))
	t.Cleanup(func() { _ = tr.Close() })
	catalogue, _, err := mock.Load(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return New(Options{
		Transport: tr, Keys: staticKeys{key: key}, BaseURL: cfg.API.BaseURL, Catalogue: catalogue,
		DefaultContext: cfg.API.DefaultContext, MaxTokens: liveMaxTokens,
		MaxEvent: int(cfg.API.MaxEvent), MaxResponse: int64(cfg.API.MaxResponse),
	})
}

func liveCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	t.Cleanup(cancel)
	return ctx
}

func TestLiveModels(t *testing.T) {
	p := liveProvider(t)
	models, err := p.Models(liveCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(models, func(m domain.Model) bool { return m.ID == liveModel }) {
		t.Fatalf("%s not listed", liveModel)
	}
	for _, m := range models {
		known := slices.ContainsFunc(p.opts.Catalogue, func(c domain.Model) bool { return c.ID == m.ID })
		t.Logf("listed %-40s in catalogue: %v", m.ID, known)
	}
	for _, c := range p.opts.Catalogue {
		if !slices.ContainsFunc(models, func(m domain.Model) bool { return m.ID == c.ID }) {
			t.Logf("CHECK: catalogue model %s is not listed for this key", c.ID)
		}
	}
}

func TestLiveStream(t *testing.T) {
	p := liveProvider(t)
	req := domain.Request{Model: liveModel, Messages: []domain.Message{{Role: domain.RoleUser, Text: "Reply with the single word: pong"}}}
	var acc domain.Accumulator
	var usages, dones int
	for c, err := range p.Stream(liveCtx(t), req) {
		if err != nil {
			t.Fatal(err)
		}
		switch c.(type) {
		case domain.UsageChunk:
			usages++
		case domain.DoneChunk:
			dones++
		}
		acc.Add(c)
	}
	msg := acc.Message("live", time.Time{})
	t.Logf("text %q, thinking %d chars, stop %s, usage %+v", msg.Text, len(msg.Thinking), acc.Stop(), msg.Usage)
	if msg.Text == "" && msg.Thinking == "" {
		t.Fatal("no answer")
	}
	if dones != 1 || usages != 1 || msg.Usage.InputTokens == 0 {
		t.Fatalf("want one usage and one done chunk with real counts: usages %d dones %d", usages, dones)
	}
}

func TestLiveToolCall(t *testing.T) {
	p := liveProvider(t)
	req := domain.Request{
		Model:    liveModel,
		Messages: []domain.Message{{Role: domain.RoleUser, Text: "Call the get_time tool for Europe/Rome. Do not answer in text."}},
		Tools: []domain.ToolSpec{{
			Name: "get_time", Description: "Returns the current time in a time zone.",
			Schema: json.RawMessage(`{"type":"object","properties":{"zone":{"type":"string"}},"required":["zone"]}`),
		}},
	}
	var acc domain.Accumulator
	for c, err := range p.Stream(liveCtx(t), req) {
		if err != nil {
			t.Fatal(err)
		}
		acc.Add(c)
	}
	msg := acc.Message("live", time.Time{})
	t.Logf("stop %s, calls %+v", acc.Stop(), msg.ToolCalls)
	if len(msg.ToolCalls) == 0 {
		t.Logf("CHECK: the model answered in text instead of calling the tool: %q", msg.Text)
		return
	}
	if acc.Stop() != domain.StopToolUse || msg.ToolCalls[0].ID == "" || !json.Valid(msg.ToolCalls[0].Args) {
		t.Fatalf("malformed tool call: %+v", msg.ToolCalls[0])
	}
}

func TestLiveContinuation(t *testing.T) {
	p := liveProvider(t)
	req := domain.Request{Model: liveModel, Messages: []domain.Message{
		{Role: domain.RoleUser, Text: "Count from one to ten in words, separated by spaces."},
		{Role: domain.RoleAssistant, Text: "one two three four"},
	}}
	var acc domain.Accumulator
	for c, err := range p.Stream(liveCtx(t), req) {
		if err != nil {
			t.Fatal(err)
		}
		acc.Add(c)
	}
	// Whether the model continues ("five six ...") or restarts ("one
	// two ...") decides how much the resilience overlap guard trims.
	t.Logf("CHECK: continuation after %q: %q", "one two three four", acc.Message("live", time.Time{}).Text)
}

func TestLiveBadKey(t *testing.T) {
	p := liveProvider(t)
	p.opts.Keys = staticKeys{key: "ws_invalid_key_for_testing"}
	_, err := p.Models(liveCtx(t))
	var apiErr *domain.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != domain.APIInvalidKey {
		t.Fatalf("err = %v, want invalid_api_key", err)
	}
}
