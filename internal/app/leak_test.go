package app

import (
	"os"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// TestMain fails the package if any test leaves a goroutine running.
// It also hides a developer's API key, so the stacks these tests build
// run on the mock and never reach the network.
// liveKey is the key the live tests may use, taken out of the
// environment so no other test reaches the real API by accident.
var liveKey string

func TestMain(m *testing.M) {
	env := config.Defaults().API.KeyEnv
	if os.Getenv(config.LiveTestEnv) == "1" {
		liveKey = os.Getenv(env)
	}
	_ = os.Unsetenv(env)
	goleak.VerifyTestMain(m)
}
