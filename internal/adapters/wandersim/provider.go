// Package wandersim implements ports.Provider over the wandersim API,
// which speaks the OpenAI Chat Completions format. Every request goes
// through ports.Transport (the wreq sidecar, docs/adr/0002); the API key
// comes from a ports.KeySource on every call, so a key saved mid-session
// is used at once.
//
// Retries, resumption and the account-wide concurrency limit are the
// middleware's job (mw/resilience, mw/upstream); this package makes one
// request per call and reports failures as typed errors:
// *domain.APIError for the API's documented error replies,
// *ports.StatusError for other non-2xx replies, *ports.TransportError
// from the transport.
package wandersim

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// API paths and headers (wandersim.lol/docs).
const (
	pathChat        = "/chat/completions"
	pathModels      = "/models"
	headerAuth      = "Authorization"
	headerType      = "Content-Type"
	headerAccept    = "Accept"
	headerRetry     = "Retry-After"
	bearer          = "Bearer "
	typeJSON        = "application/json"
	typeEventStream = "text/event-stream"
)

// Options configures the provider.
type Options struct {
	Transport ports.Transport
	Keys      ports.KeySource
	// BaseURL is the API root, e.g. https://wandersim.lol/v1.
	BaseURL string
	// Catalogue is the embedded model catalogue: pricing, context, tags.
	Catalogue []domain.Model
	// DefaultContext is the context window of a model the API lists but
	// the catalogue does not know.
	DefaultContext int64
	// MaxTokens caps one answer; 0 sends no cap.
	MaxTokens int
	// EffortField and EffortValues map the reasoning effort onto a
	// request field; an empty field sends nothing.
	EffortField  string
	EffortValues map[domain.Effort]json.RawMessage
	// MaxEvent caps one streamed event; MaxResponse caps a whole
	// non-streamed body.
	MaxEvent    int
	MaxResponse int64
}

// Provider talks to the wandersim API.
type Provider struct{ opts Options }

var _ ports.Provider = (*Provider)(nil)

// New returns a provider.
func New(opts Options) *Provider { return &Provider{opts: opts} }

// request sends one authorised request. The caller closes the body of a
// 2xx response; any other status is decoded into its error here.
func (p *Provider) request(ctx context.Context, method, path string, body []byte, accept string) (*ports.HTTPResponse, error) {
	key, err := p.opts.Keys.APIKey(ctx)
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set(headerAuth, bearer+key.Reveal())
	h.Set(headerAccept, accept)
	if body != nil {
		h.Set(headerType, typeJSON)
	}
	resp, err := p.opts.Transport.Do(ctx, ports.HTTPRequest{Method: method, URL: p.opts.BaseURL + path, Header: h, Body: body})
	if err != nil {
		return nil, err
	}
	if resp.Status >= http.StatusOK && resp.Status < http.StatusMultipleChoices {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := readLimited(resp.Body, p.opts.MaxResponse)
	return nil, replyError(resp.Status, resp.Header.Get(headerRetry), raw)
}

// readLimited reads at most limit bytes of r, failing past that.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return raw, err
	}
	if int64(len(raw)) > limit {
		return raw[:limit], fmt.Errorf("%w: over %d bytes", ErrTooLarge, limit)
	}
	return raw, nil
}

// modelList is the API's GET /models reply (OpenAI list shape).
type modelList struct {
	Data []struct {
		ID domain.ModelID `json:"id"`
	} `json:"data"`
}

// Models lists the models the key can call, in the catalogue's order,
// enriched with the catalogue's pricing, context, tags and capabilities.
// A model the catalogue does not know is listed after the known ones,
// unpriced, with the default context; a catalogue model the API does not
// list is left out.
func (p *Provider) Models(ctx context.Context) ([]domain.Model, error) {
	resp, err := p.request(ctx, http.MethodGet, pathModels, nil, typeJSON)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := readLimited(resp.Body, p.opts.MaxResponse)
	if err != nil {
		return nil, err
	}
	var list modelList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%w: models: %w", ErrProtocol, err)
	}
	live := make([]domain.ModelID, 0, len(list.Data))
	for _, m := range list.Data {
		if m.ID != "" && !slices.Contains(live, m.ID) {
			live = append(live, m.ID)
		}
	}
	return merge(p.opts.Catalogue, live, p.opts.DefaultContext), nil
}

// merge keeps the catalogue entries live lists, then appends the live
// ids the catalogue lacks.
func merge(catalogue []domain.Model, live []domain.ModelID, defaultContext int64) []domain.Model {
	out := make([]domain.Model, 0, len(live))
	for _, m := range catalogue {
		if slices.Contains(live, m.ID) {
			out = append(out, m)
		}
	}
	for _, id := range live {
		if !slices.ContainsFunc(catalogue, func(m domain.Model) bool { return m.ID == id }) {
			out = append(out, domain.Model{ID: id, ContextTokens: defaultContext})
		}
	}
	return out
}
