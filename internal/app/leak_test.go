package app

import (
	"os"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// liveKey is the key the live tests may use, taken out of the
// environment so no other test reaches the real API by accident.
var liveKey string

// TestMain fails the package if any test leaves a goroutine running.
// It also hides a developer's API key, so no stack these tests build
// ever reaches the network with it.
func TestMain(m *testing.M) {
	env := config.Defaults().API.KeyEnv
	if os.Getenv(config.LiveTestEnv) == "1" {
		liveKey = os.Getenv(env)
	}
	_ = os.Unsetenv(env)
	goleak.VerifyTestMain(m)
}

// mockConfig is the default configuration with the scripted mock
// chosen explicitly, as tests, demos and screenshots do: the default
// provider is wandersim, which fails every turn without a key.
func mockConfig() config.Config {
	cfg := config.Defaults()
	cfg.API.Provider = domain.ProviderMock
	return cfg
}
