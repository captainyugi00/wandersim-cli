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
func TestMain(m *testing.M) {
	_ = os.Unsetenv(config.Defaults().API.KeyEnv)
	goleak.VerifyTestMain(m)
}
