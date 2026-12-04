package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/wandersim"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/resilience"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// envKeys reads the API key from the environment variable api.key_env,
// on every call.
//
// It is a stand-in: #156 replaces it with the real key store (the
// environment, then a key file, saved by /login).
type envKeys struct {
	name   string
	getenv func(string) string
}

var _ ports.KeySource = envKeys{}

// APIKey implements ports.KeySource.
func (k envKeys) APIKey(context.Context) (domain.APIKey, error) {
	key := domain.APIKey(strings.TrimSpace(k.getenv(k.name)))
	if key.Empty() {
		return "", ports.ErrNoAPIKey
	}
	return key, nil
}

// lazyTransport is the process's one wreq transport (docs/adr/0002).
// The sidecar sources are installed, and the transport built, on the
// first request, so a session on the mock never touches either.
type lazyTransport struct {
	cfg      config.Transport
	stateDir string

	once sync.Once
	tr   *wreq.Transport
	err  error
}

var _ ports.Transport = (*lazyTransport)(nil)

func (l *lazyTransport) get() (*wreq.Transport, error) {
	l.once.Do(func() {
		dir, err := wreq.Install(sidecar.FS(), filepath.Join(l.stateDir, sidecarCacheDir))
		if err != nil {
			l.err = &ports.TransportError{Kind: ports.TransportUnavailable, Msg: err.Error()}
			return
		}
		l.tr = wreq.New(wreq.FromConfig(l.cfg, dir))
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

// providers wires the model backends: the wandersim API behind the
// account-wide gate and the retry middleware, the mock behind its own
// retry middleware, and the switch that picks one per call.
func providers(cfg config.Config, catalogue []domain.Model, mock ports.Provider, tr ports.Transport, keys ports.KeySource, gate *upstream.Gate) *upstream.Switch {
	api := wandersim.New(wandersim.Options{
		Transport: tr, Keys: keys, BaseURL: cfg.API.BaseURL, Catalogue: catalogue,
		DefaultContext: cfg.API.DefaultContext, MaxTokens: cfg.API.MaxTokens,
		EffortField: cfg.API.Effort.Field, EffortValues: cfg.API.Effort.Values,
		MaxEvent: int(cfg.API.MaxEvent), MaxResponse: int64(cfg.API.MaxResponse),
	})
	gated := resilience.SystemDeps()
	gated.Gate = gate.Acquire
	return upstream.NewSwitch(cfg.API.Provider, keys,
		resilience.Wrap(api, cfg.Retry, gated),
		resilience.Wrap(mock, cfg.Retry, resilience.SystemDeps()))
}

// systemKeys is the key source the CLI runs with.
func systemKeys(cfg config.API) ports.KeySource { return envKeys{name: cfg.KeyEnv, getenv: os.Getenv} }
