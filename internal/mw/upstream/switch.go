package upstream

import (
	"context"
	"iter"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Switch is a [ports.Provider] that sends every call to the backend its
// mode names, and never falls back from one to the other. In wandersim
// mode it asks the key source before each call: without a key the call
// fails with [ports.ErrNoAPIKey] before any request is built. A key saved
// mid-session (/login) therefore takes effect on the next call, without
// a restart, and one removed (/logout) fails the next call the same way.
// The mock answers only in mock mode (docs/adr/0008).
type Switch struct {
	mode domain.ProviderMode
	keys ports.KeySource
	api  ports.Provider
	mock ports.Provider
}

var _ ports.Provider = (*Switch)(nil)

// NewSwitch returns a switch between api and mock in mode.
func NewSwitch(mode domain.ProviderMode, keys ports.KeySource, api, mock ports.Provider) *Switch {
	return &Switch{mode: mode, keys: keys, api: api, mock: mock}
}

// Pick returns the provider the next call goes to, or why none can
// answer: ports.ErrNoAPIKey in wandersim mode without a key.
func (s *Switch) Pick(ctx context.Context) (ports.Provider, error) {
	if err := Ready(ctx, s.mode, s.keys); err != nil {
		return nil, err
	}
	switch s.mode {
	case domain.ProviderMock:
		return s.mock, nil
	case domain.ProviderWandersim:
		return s.api, nil
	default:
		return s.api, nil
	}
}

// Ready reports why a call in mode cannot run now: in wandersim mode
// the key source's error, ports.ErrNoAPIKey when no key is set; nil in
// mock mode. It is cheap (an environment lookup, a cached file read), so
// callers ask it before every turn.
func Ready(ctx context.Context, mode domain.ProviderMode, keys ports.KeySource) error {
	switch mode {
	case domain.ProviderMock:
		return nil
	case domain.ProviderWandersim:
		_, err := keys.APIKey(ctx)
		return err
	default:
		return nil
	}
}

// Models lists the catalogue of the provider that would answer now.
func (s *Switch) Models(ctx context.Context) ([]domain.Model, error) {
	p, err := s.Pick(ctx)
	if err != nil {
		return nil, err
	}
	return p.Models(ctx)
}

// Stream runs req on the provider picked for it.
func (s *Switch) Stream(ctx context.Context, req domain.Request) iter.Seq2[domain.Chunk, error] {
	return func(yield func(domain.Chunk, error) bool) {
		p, err := s.Pick(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		for c, err := range p.Stream(ctx, req) {
			if !yield(c, err) || err != nil {
				return
			}
		}
	}
}
