package wandersim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const testKey = domain.APIKey("ws_testkey_000000000000")

type staticKeys struct {
	key domain.APIKey
	err error
}

func (k staticKeys) APIKey(context.Context) (domain.APIKey, error) { return k.key, k.err }

// trackedBody is a response body that records being closed.
type trackedBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *trackedBody) Close() error { b.closed.Store(true); return nil }

// fakeTransport answers every request with one canned reply and records
// the requests.
type fakeTransport struct {
	mu     sync.Mutex
	status int
	header http.Header
	body   func() io.Reader
	err    error
	reqs   []ports.HTTPRequest
	bodies []*trackedBody
}

func (f *fakeTransport) Do(_ context.Context, req ports.HTTPRequest) (*ports.HTTPResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return nil, f.err
	}
	b := &trackedBody{Reader: f.body()}
	f.bodies = append(f.bodies, b)
	return &ports.HTTPResponse{Status: f.status, Header: f.header, Body: b}, nil
}

func (f *fakeTransport) Close() error { return nil }

func fixture(t *testing.T, name string) func() io.Reader {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return func() io.Reader { return bytes.NewReader(raw) }
}

func reply(status int, body string) *fakeTransport {
	return &fakeTransport{status: status, header: http.Header{}, body: func() io.Reader { return strings.NewReader(body) }}
}

func newProvider(tr ports.Transport, catalogue ...domain.Model) *Provider {
	return New(Options{
		Transport: tr, Keys: staticKeys{key: testKey}, BaseURL: "https://api.test/v1",
		Catalogue: catalogue, DefaultContext: 4096, MaxTokens: 512,
		MaxEvent: 1 << 16, MaxResponse: 1 << 16,
	})
}

// drained is a stream folded up.
type drained struct {
	acc    domain.Accumulator
	chunks []domain.Chunk
	err    error
}

func drain(p *Provider, req domain.Request) drained {
	var d drained
	for c, err := range p.Stream(context.Background(), req) {
		if err != nil {
			d.err = err
			break
		}
		d.chunks = append(d.chunks, c)
		d.acc.Add(c)
	}
	return d
}

var ask = domain.Request{Model: "glm-5.3-flash", Messages: []domain.Message{{Role: domain.RoleUser, Text: "hi"}}}

func TestStreamFixtures(t *testing.T) {
	tests := []struct {
		fixture  string
		text     string
		thinking string
		calls    []domain.ToolCall
		usage    domain.Usage
		stop     domain.StopReason
	}{
		{
			fixture: "text.sse", text: "Hello, world!", stop: domain.StopEnd,
			usage: domain.Usage{InputTokens: 12, OutputTokens: 4},
		},
		{
			fixture: "reasoning.sse", text: "42", thinking: "The user wants a number.", stop: domain.StopMaxTokens,
			usage: domain.Usage{InputTokens: 1000, CachedInputTokens: 800, OutputTokens: 20, ThinkingTokens: 100},
		},
		{
			fixture: "tools.sse", text: "Reading both.", stop: domain.StopToolUse,
			calls: []domain.ToolCall{
				{ID: "call_a", Name: "read_file", Args: json.RawMessage(`{"path":"main.go"}`)},
				{ID: "call_b", Name: "grep", Args: json.RawMessage(`{"pattern":"TODO"}`)},
			},
			usage: domain.Usage{InputTokens: 300, OutputTokens: 40},
		},
		{
			// Recorded from the live API: the final count arrives twice,
			// the second time without the cached-token detail.
			fixture: "repeated_usage.sse", text: "pong", stop: domain.StopEnd,
			usage: domain.Usage{InputTokens: 142, CachedInputTokens: 40, OutputTokens: 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			tr := &fakeTransport{status: http.StatusOK, body: fixture(t, tt.fixture)}
			d := drain(newProvider(tr), ask)
			if d.err != nil {
				t.Fatal(d.err)
			}
			msg := d.acc.Message("m", time.Time{})
			if msg.Text != tt.text || msg.Thinking != tt.thinking {
				t.Fatalf("text %q thinking %q", msg.Text, msg.Thinking)
			}
			if msg.Usage != tt.usage {
				t.Fatalf("usage %+v, want %+v", msg.Usage, tt.usage)
			}
			if d.acc.Stop() != tt.stop {
				t.Fatalf("stop %s, want %s", d.acc.Stop(), tt.stop)
			}
			if len(msg.ToolCalls) != len(tt.calls) {
				t.Fatalf("calls %+v", msg.ToolCalls)
			}
			for i, c := range tt.calls {
				got := msg.ToolCalls[i]
				if got.ID != c.ID || got.Name != c.Name || string(got.Args) != string(c.Args) {
					t.Fatalf("call %d = %+v, want %+v", i, got, c)
				}
			}
			if _, done := d.chunks[len(d.chunks)-1].(domain.DoneChunk); !done {
				t.Fatal("stream must end with a done chunk")
			}
			if !tr.bodies[0].closed.Load() {
				t.Fatal("body not closed")
			}
		})
	}
}

func TestDeltasArriveIncrementally(t *testing.T) {
	tr := &fakeTransport{status: http.StatusOK, body: fixture(t, "text.sse")}
	d := drain(newProvider(tr), ask)
	var texts []string
	for _, c := range d.chunks {
		if td, ok := c.(domain.TextDelta); ok {
			texts = append(texts, td.Text)
		}
	}
	if strings.Join(texts, "|") != "Hello|, world|!" {
		t.Fatalf("deltas %q", texts)
	}
}

func TestRequestBody(t *testing.T) {
	tr := &fakeTransport{status: http.StatusOK, body: fixture(t, "text.sse")}
	p := newProvider(tr)
	req := domain.Request{
		Model: "glm-5.3", System: "be brief", Effort: domain.EffortHigh,
		Tools: []domain.ToolSpec{
			{Name: "read_file", Description: "read", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)},
			{Name: "now", Description: "time"},
		},
		Messages: []domain.Message{
			{Role: domain.RoleUser, Text: "read it"},
			{Role: domain.RoleAssistant, Thinking: "secret", ToolCalls: []domain.ToolCall{{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"a"}`)}}},
			{Role: domain.RoleTool, ToolResult: &domain.ToolResult{CallID: "c1", Content: "file body"}},
			{Role: domain.RoleAssistant, Text: "The file says"},
		},
	}
	if d := drain(p, req); d.err != nil {
		t.Fatal(d.err)
	}
	sent := tr.reqs[0]
	if sent.Method != http.MethodPost || sent.URL != "https://api.test/v1/chat/completions" {
		t.Fatalf("%s %s", sent.Method, sent.URL)
	}
	if sent.Header.Get("Authorization") != "Bearer "+testKey.Reveal() || sent.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", sent.Header)
	}
	want := `{"model":"glm-5.3","messages":[` +
		`{"role":"system","content":"be brief"},` +
		`{"role":"user","content":"read it"},` +
		`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]},` +
		`{"role":"tool","content":"file body","tool_call_id":"c1"},` +
		`{"role":"assistant","content":"The file says"}],` +
		`"tools":[{"type":"function","function":{"name":"read_file","description":"read","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}},` +
		`{"type":"function","function":{"name":"now","description":"time","parameters":{"type":"object","properties":{}}}}],` +
		`"max_tokens":512,"stream":true,"stream_options":{"include_usage":true}}`
	if string(sent.Body) != want {
		t.Fatalf("body\n got %s\nwant %s", sent.Body, want)
	}
	if strings.Contains(string(sent.Body), "secret") || strings.Contains(string(sent.Body), "effort") {
		t.Fatal("thinking and an unmapped effort must not be sent")
	}
}

func TestEffortMapping(t *testing.T) {
	tr := &fakeTransport{status: http.StatusOK, body: fixture(t, "text.sse")}
	p := newProvider(tr)
	p.opts.EffortField = "reasoning_effort"
	p.opts.EffortValues = map[domain.Effort]json.RawMessage{domain.EffortHigh: json.RawMessage(`"high"`)}
	for _, e := range []domain.Effort{domain.EffortHigh, domain.EffortLow} {
		req := ask
		req.Effort = e
		if d := drain(p, req); d.err != nil {
			t.Fatal(d.err)
		}
	}
	if !strings.Contains(string(tr.reqs[0].Body), `"reasoning_effort":"high"`) {
		t.Fatalf("mapped effort missing: %s", tr.reqs[0].Body)
	}
	if strings.Contains(string(tr.reqs[1].Body), "reasoning_effort") {
		t.Fatalf("unmapped effort sent: %s", tr.reqs[1].Body)
	}
}

func TestErrorReplies(t *testing.T) {
	tests := []struct {
		status int
		body   string
		code   domain.APIErrorCode
		raw    string
		retry  bool
	}{
		{400, `{"error":{"message":"bad json","type":"invalid_request_error","code":"invalid_json"}}`, domain.APIInvalidRequest, "invalid_json", false},
		{400, `{"error":{"message":"bad n","type":"invalid_request_error","code":"invalid_n"}}`, domain.APIInvalidRequest, "invalid_n", false},
		{401, `{"error":{"message":"Invalid API key","type":"authentication_error","code":"invalid_api_key"}}`, domain.APIInvalidKey, "invalid_api_key", false},
		{402, `{"error":{"message":"Top up","type":"billing_error","code":"insufficient_balance"}}`, domain.APIInsufficientBalance, "insufficient_balance", false},
		{403, `{"error":{"message":"Suspended","type":"permission_error","code":"account_suspended"}}`, domain.APIAccountSuspended, "account_suspended", false},
		{404, `{"error":{"message":"No such model","type":"invalid_request_error","code":"model_not_found"}}`, domain.APIModelNotFound, "model_not_found", false},
		{429, `{"error":{"message":"Slow down","type":"rate_limit_error","code":"too_many_requests"}}`, domain.APITooManyRequests, "too_many_requests", true},
		{502, `{"error":{"message":"Upstream down","type":"server_error","code":"upstream_unavailable"}}`, domain.APIUpstreamUnavailable, "upstream_unavailable", true},
		{503, `{"error":{"message":"Model busy","type":"server_error","code":"model_unavailable"}}`, domain.APIModelUnavailable, "model_unavailable", true},
		{400, `{"error":{"message":"context too long","type":"invalid_request_error","code":"context_length_exceeded"}}`, domain.APIUnknown, "context_length_exceeded", false},
		{400, `{"error":{"message":"The model refused the tool schema","type":"model_error"}}`, domain.APIModelError, "", false},
		{500, `{"error":{"message":"odd","code":1234}}`, domain.APIUnknown, "1234", false},
		// A rate limit under a code the client does not know: judged by
		// its status, as the live API's per-key limit reply is.
		{429, `{"error":{"message":"Too many requests. Retry shortly.","code":"rate_limited"}}`, domain.APIUnknown, "rate_limited", true},
		{502, `{"error":{"message":"odd gateway","code":"gateway_gone"}}`, domain.APIUnknown, "gateway_gone", true},
		{503, `<html>Service Unavailable</html>`, domain.APIModelUnavailable, "model_unavailable", true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			tr := reply(tt.status, tt.body)
			d := drain(newProvider(tr), ask)
			var apiErr *domain.APIError
			if !errors.As(d.err, &apiErr) {
				t.Fatalf("err = %v, want *domain.APIError", d.err)
			}
			if apiErr.Status != tt.status || apiErr.Code != tt.code || apiErr.Raw != tt.raw || apiErr.Message == "" {
				t.Fatalf("got %+v", apiErr)
			}
			// An unreachable upstream is one model's: the error names it.
			if apiErr.Model != ask.Model || !strings.Contains(d.err.Error(), string(ask.Model)) {
				t.Fatalf("error %q does not name the model %s", d.err, ask.Model)
			}
			if ports.IsRetryable(d.err) != tt.retry {
				t.Fatalf("retryable = %v", !tt.retry)
			}
			if len(d.chunks) != 0 || !tr.bodies[0].closed.Load() {
				t.Fatal("an error reply yields no chunks and closes its body")
			}
		})
	}
}

func TestRetryAfterAndUndocumentedStatus(t *testing.T) {
	tr := reply(http.StatusTooManyRequests, `{"error":{"message":"wait","code":"too_many_requests"}}`)
	tr.header.Set("Retry-After", "3")
	d := drain(newProvider(tr), ask)
	if ports.RetryDelay(d.err) != 3*time.Second || !ports.IsRetryable(d.err) {
		t.Fatalf("err %v delay %v", d.err, ports.RetryDelay(d.err))
	}
	var apiErr *domain.APIError
	if !errors.As(d.err, &apiErr) || apiErr.Code != domain.APITooManyRequests {
		t.Fatalf("err = %v", d.err)
	}

	d = drain(newProvider(reply(http.StatusGatewayTimeout, "gateway timeout")), ask)
	var status *ports.StatusError
	if !errors.As(d.err, &status) || status.Status != http.StatusGatewayTimeout || !ports.IsRetryable(d.err) {
		t.Fatalf("err = %v", d.err)
	}
}

func TestMidStreamError(t *testing.T) {
	tr := &fakeTransport{status: http.StatusOK, body: fixture(t, "midstream_error.sse")}
	d := drain(newProvider(tr), ask)
	var apiErr *domain.APIError
	if !errors.As(d.err, &apiErr) || apiErr.Code != domain.APIUpstreamUnavailable || apiErr.Message != "upstream provider went away" || apiErr.Model != ask.Model {
		t.Fatalf("err = %v", d.err)
	}
	if !ports.IsRetryable(d.err) || d.acc.Message("m", time.Time{}).Text != "Partial" {
		t.Fatal("text before the error must arrive and the error must retry")
	}
}

func TestTruncatedStreamIsRetryable(t *testing.T) {
	tr := &fakeTransport{status: http.StatusOK, body: fixture(t, "truncated.sse")}
	d := drain(newProvider(tr), ask)
	if !errors.Is(d.err, ErrTruncated) || !ports.IsRetryable(d.err) {
		t.Fatalf("err = %v", d.err)
	}
}

func TestMissingUsageIsEstimated(t *testing.T) {
	body := "data: {\"choices\":[{\"delta\":{\"content\":\"four char\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	d := drain(newProvider(reply(http.StatusOK, body)), ask)
	u := d.acc.Message("m", time.Time{}).Usage
	if d.err != nil || u.InputTokens == 0 || u.OutputTokens == 0 {
		t.Fatalf("usage %+v err %v", u, d.err)
	}
}

func TestNoKey(t *testing.T) {
	tr := reply(http.StatusOK, "")
	p := newProvider(tr)
	p.opts.Keys = staticKeys{err: ports.ErrNoAPIKey}
	if d := drain(p, ask); !errors.Is(d.err, ports.ErrNoAPIKey) || len(tr.reqs) != 0 {
		t.Fatalf("err %v, %d requests", d.err, len(tr.reqs))
	}
	if _, err := p.Models(context.Background()); !errors.Is(err, ports.ErrNoAPIKey) {
		t.Fatal(err)
	}
}

func TestTransportErrorPassesThrough(t *testing.T) {
	tr := &fakeTransport{err: &ports.TransportError{Kind: ports.TransportConnect, Msg: "refused"}}
	d := drain(newProvider(tr), ask)
	var te *ports.TransportError
	if !errors.As(d.err, &te) || !ports.IsRetryable(d.err) {
		t.Fatalf("err = %v", d.err)
	}
}

// endless is a body that sends one event, then blocks until closed, as
// a live stream does between tokens.
type endless struct {
	first  []byte
	closed chan struct{}
	once   sync.Once
}

func (e *endless) Read(p []byte) (int, error) {
	if len(e.first) > 0 {
		n := copy(p, e.first)
		e.first = e.first[n:]
		return n, nil
	}
	<-e.closed
	return 0, io.ErrClosedPipe
}

func (e *endless) Close() error { e.once.Do(func() { close(e.closed) }); return nil }

type endlessTransport struct {
	body *endless
	ctx  context.Context
}

func (t *endlessTransport) Do(ctx context.Context, _ ports.HTTPRequest) (*ports.HTTPResponse, error) {
	t.ctx = ctx
	return &ports.HTTPResponse{Status: http.StatusOK, Header: http.Header{}, Body: t.body}, nil
}

func (t *endlessTransport) Close() error { return nil }

func TestBreakingOutClosesTheBodyAndCancels(t *testing.T) {
	body := &endless{
		first:  []byte("data: {\"choices\":[{\"delta\":{\"content\":\"tick\"}}]}\n\n"),
		closed: make(chan struct{}),
	}
	tr := &endlessTransport{body: body}
	for c, err := range newProvider(tr).Stream(context.Background(), ask) {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := c.(domain.TextDelta); ok {
			break
		}
	}
	select {
	case <-body.closed:
	default:
		t.Fatal("body still open after the consumer broke out")
	}
	if tr.ctx.Err() == nil {
		t.Fatal("request context still live after the consumer broke out")
	}
}

func TestModelsMergesTheCatalogue(t *testing.T) {
	catalogue := []domain.Model{
		{ID: "glm-5.3-flash", Family: "GLM", ContextTokens: 1_000_000, Pricing: domain.Pricing{InputPerM: 5000}},
		{ID: "kimi-k3.1-pro", Family: "Kimi", Vision: true, ContextTokens: 1_000_000},
		{ID: "retired-model", Family: "Old"},
	}
	tr := reply(http.StatusOK, `{"object":"list","data":[{"id":"kimi-k3.1-pro","object":"model"},{"id":"brand-new","object":"model"},{"id":"glm-5.3-flash","object":"model"}]}`)
	models, err := newProvider(tr, catalogue...).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, string(m.ID))
	}
	if strings.Join(ids, ",") != "glm-5.3-flash,kimi-k3.1-pro,brand-new" {
		t.Fatalf("ids %v", ids)
	}
	if models[0].Pricing.InputPerM != 5000 || !models[1].Vision {
		t.Fatal("catalogue data lost")
	}
	if models[2].ContextTokens != 4096 || models[2].Pricing != (domain.Pricing{}) {
		t.Fatalf("unknown model %+v", models[2])
	}
	if sent := tr.reqs[0]; sent.Method != http.MethodGet || sent.URL != "https://api.test/v1/models" || sent.Body != nil {
		t.Fatalf("%s %s", sent.Method, sent.URL)
	}
}

func TestModelsError(t *testing.T) {
	_, err := newProvider(reply(http.StatusUnauthorized, `{"error":{"message":"bad key","code":"invalid_api_key"}}`)).Models(context.Background())
	var apiErr *domain.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != domain.APIInvalidKey {
		t.Fatalf("err = %v", err)
	}
}

func TestKeyNeverInErrors(t *testing.T) {
	d := drain(newProvider(reply(http.StatusUnauthorized, `{"error":{"message":"bad key","code":"invalid_api_key"}}`)), ask)
	if strings.Contains(d.err.Error(), testKey.Reveal()) {
		t.Fatal("key leaked into an error")
	}
}
