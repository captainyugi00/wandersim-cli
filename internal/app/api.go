package app

import (
	"context"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// lazyTransport is the process's one wreq transport (docs/adr/0002).
// The sidecar sources are installed, and the transport built, on the
// first request, so a session on the mock never touches either.
type lazyTransport struct {
	cfg      config.Transport
	stateDir string

	once sync.Once
	tr   ports.Transport
	err  error
}

var _ ports.Transport = (*lazyTransport)(nil)

func (l *lazyTransport) get() (ports.Transport, error) {
	l.once.Do(func() {
		// The sidecar runs on the private Python environment once it is
		// ready (docs/adr/0007).
		tr, err := newSidecar(l.cfg, l.stateDir, newPyEnv(l.cfg, l.stateDir))
		if err != nil {
			l.err = &ports.TransportError{Kind: ports.TransportUnavailable, Msg: err.Error()}
			return
		}
		l.tr = tr
	})
	return l.tr, l.err
}

// Do implements ports.Transport.
func (l *lazyTransport) Do(ctx context.Context, req ports.HTTPRequest) (*ports.HTTPResponse, error) {
	tr, err := l.get()
	if err != nil {
		return nil, err
	}
	return tr.Do(ctx, req)
}

// Close implements ports.Transport. Closing before the first request
// only stops a later one from starting the sidecar.
func (l *lazyTransport) Close() error {
	l.once.Do(func() { l.err = &ports.TransportError{Kind: ports.TransportUnavailable, Msg: "transport closed"} })
	if l.tr != nil {
		return l.tr.Close()
	}
	return nil
}

// wandersimAPI is the wandersim provider over tr, with the key from keys.
func wandersimAPI(cfg config.Config, catalogue []domain.Model, tr ports.Transport, keys ports.KeySource) *wandersim.Provider {
	return wandersim.New(wandersim.Options{
		Transport: tr, Keys: keys, BaseURL: cfg.API.BaseURL, Catalogue: catalogue,
		DefaultContext: cfg.API.DefaultContext, MaxTokens: cfg.API.MaxTokens,
		EffortField: cfg.API.Effort.Field, EffortValues: cfg.API.Effort.Values,
		MaxEvent: int(cfg.API.MaxEvent), MaxResponse: int64(cfg.API.MaxResponse),
	})
}

// modelsWith lists the API's models with the key from src, past the
// switch and retries, so /login checks the key it is given and a
// refused key fails at once.
func modelsWith(cfg config.Config, catalogue []domain.Model, tr ports.Transport, gate *upstream.Gate) func(context.Context, ports.KeySource) ([]domain.Model, error) {
	return func(ctx context.Context, src ports.KeySource) (models []domain.Model, err error) {
		release, err := gate.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { release(err) }()
		return wandersimAPI(cfg, catalogue, tr, src).Models(ctx)
	}
}
