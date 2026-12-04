package ports

import (
	"context"
	"errors"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// ErrNoAPIKey is returned when no wandersim API key is configured.
var ErrNoAPIKey = errors.New("no wandersim API key")

// KeySource supplies the wandersim API key. It is read per request, so
// a /login or /logout takes effect on the next call without a restart.
type KeySource interface {
	// APIKey returns the current key, or ErrNoAPIKey.
	APIKey(ctx context.Context) (domain.APIKey, error)
}

// KeyStore is a KeySource the user can change.
type KeyStore interface {
	KeySource
	// Save stores key, replacing any stored key.
	Save(ctx context.Context, key domain.APIKey) error
	// Forget removes the stored key. A key from the environment stays.
	Forget(ctx context.Context) error
}
