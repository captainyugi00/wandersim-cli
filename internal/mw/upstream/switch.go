package upstream

import (
	"context"
	"errors"
	"iter"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Switch is a [ports.Provider] that picks the backend for every call.
// In auto mode it asks the key source each time: with a key the API
// answers, without one the mock does. A key saved mid-session (/login)
// therefore takes effect on the next call, without a restart, and one
// removed (/logout) falls back to the mock the same way.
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

// Pick returns the provider the next call goes to.
func (s *Switch) Pick(ctx context.Context) (ports.Provider, error) {
	switch s.mode {
	case domain.ProviderWandersim:
		return s.api, nil
	case domain.ProviderMock:
		return s.mock, nil
	case domain.ProviderAuto:
		_, err := s.keys.APIKey(ctx)
		switch {
		case err == nil:
			return s.api, nil
		case errors.Is(err, ports.ErrNoAPIKey):
			return s.mock, nil
		default:
			return nil, err
		}
	default:
		return s.mock, nil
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
