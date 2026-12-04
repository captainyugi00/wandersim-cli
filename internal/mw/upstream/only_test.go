package upstream

import (
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// TestOnlyGatesItsOneBackend: in wandersim mode the one backend answers
// only with a key; in mock mode it always answers.
func TestOnlyGatesItsOneBackend(t *testing.T) {
	k := &keys{}
	api := &counted{named: "api"}
	p := Only(domain.ProviderWandersim, k, api)
	if got := answer(t, p); got != "error: "+ports.ErrNoAPIKey.Error() || api.calls.Load() != 0 {
		t.Fatalf("without a key: %s, %d calls", got, api.calls.Load())
	}
	k.set("ws_now_logged_in_1234")
	if got := answer(t, p); got != "api" {
		t.Fatalf("with a key: %s", got)
	}
	if got := answer(t, Only(domain.ProviderMock, &keys{}, named("mock"))); got != "mock" {
		t.Fatalf("mock: %s", got)
	}
}
