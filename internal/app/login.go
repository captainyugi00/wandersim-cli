package app

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/keystore"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/upstream"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// newKeys opens the API key store: the environment variable api.key_env
// first, then the key file /login saves under the state directory.
func newKeys(cfg config.Config, stateDir string) *keystore.Store {
	return keystore.New(keystore.Options{
		Env: cfg.API.KeyEnv, Dir: stateDir, File: filepath.FromSlash(cfg.Auth.KeyFile), Prefix: cfg.Auth.KeyPrefix,
	})
}

// account is what /login and /logout say about keys.
func account(cfg config.Config) commands.Account {
	a := cfg.Auth
	return commands.Account{
		Env: cfg.API.KeyEnv, Prefix: a.KeyPrefix, Timeout: a.CheckTimeout.Std(),
		Dashboard: a.Links.Dashboard, SignUp: a.Links.SignUp,
	}
}

// noKey reports whether turns fail because no API key is set: the
// provider is wandersim and there is no key. The mock needs none.
func noKey(ctx context.Context, mode domain.ProviderMode, keys ports.KeySource) bool {
	return errors.Is(upstream.Ready(ctx, mode, keys), ports.ErrNoAPIKey)
}

// fixedKey is a KeySource holding one key: the one /login is checking.
type fixedKey domain.APIKey

// APIKey implements ports.KeySource.
func (k fixedKey) APIKey(context.Context) (domain.APIKey, error) { return domain.APIKey(k), nil }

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
