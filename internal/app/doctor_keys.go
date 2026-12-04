package app

import (
	"context"
	"os"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// envKeys reads the API key from one environment variable. Placeholder
// until the keystore (#156) lands; doctor then checks that instead.
type envKeys struct{ name string }

func (k envKeys) APIKey(context.Context) (domain.APIKey, error) {
	key := domain.APIKey(os.Getenv(k.name))
	if key.Empty() {
		return "", ports.ErrNoAPIKey
	}
	return key, nil
}

// newKeySource returns the API key source doctor checks and the
// variable that sets it.
func newKeySource(config.Config, string) (ports.KeySource, string) {
	name := config.EnvPrefix + "API_KEY"
	return envKeys{name: name}, name
}
