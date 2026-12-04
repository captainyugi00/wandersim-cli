package app

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/keystore"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// newKeys opens the API key store: the environment variable first, then
// the key file /login saves under the state directory.
func newKeys(cfg config.Auth, stateDir string) *keystore.Store {
	return keystore.New(keystore.Options{
		Env: cfg.KeyEnv, Dir: stateDir, File: filepath.FromSlash(cfg.KeyFile), Prefix: cfg.KeyPrefix,
	})
}

// account is what /login and /logout say about keys.
func account(cfg config.Auth) commands.Account {
	return commands.Account{
		Env: cfg.KeyEnv, Prefix: cfg.KeyPrefix, Timeout: cfg.CheckTimeout.Std(),
		Dashboard: cfg.Links.Dashboard, SignUp: cfg.Links.SignUp,
	}
}

// noKey reports whether no API key is set, so the mock answers.
func noKey(ctx context.Context, keys ports.KeySource) bool {
	_, err := keys.APIKey(ctx)
	return errors.Is(err, ports.ErrNoAPIKey)
}

// fixedKey is a KeySource holding one key: the one /login is checking.
type fixedKey domain.APIKey

// APIKey implements ports.KeySource.
func (k fixedKey) APIKey(context.Context) (domain.APIKey, error) { return domain.APIKey(k), nil }

// errNoAPI is returned while no wandersim provider is wired to check a
// key with.
var errNoAPI = errors.New("app: the wandersim API is not wired in this build yet, so the key was not checked or saved")

// noAPI lists no models: there is no wandersim provider to ask yet.
func noAPI(context.Context, ports.KeySource) ([]domain.Model, error) { return nil, errNoAPI }

// keyCheck returns /login's checker, which lists the models a key can
// use through the stack's modelsWith, read at each check.
func (r *stack) keyCheck() keyCheck {
	return keyCheck{models: func(ctx context.Context, src ports.KeySource) ([]domain.Model, error) {
		return r.modelsWith(ctx, src)
	}}
}

// keyCheck checks a key by listing the models it can use.
type keyCheck struct {
	// models lists the catalogue with the key from src.
	models func(ctx context.Context, src ports.KeySource) ([]domain.Model, error)
}

// CheckKey implements commands.KeyChecker.
func (c keyCheck) CheckKey(ctx context.Context, key domain.APIKey) (int, error) {
	models, err := c.models(ctx, fixedKey(key))
	return len(models), err
}
