package upstream

import (
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Only returns the provider of one mode, built alone: p answers every
// call once [Ready] allows it, so in wandersim mode a call without a key
// fails with [ports.ErrNoAPIKey] before any request is built. Unlike a
// [Switch], it holds no second backend: the composition root builds the
// mock only in mock mode (docs/adr/0009).
func Only(mode domain.ProviderMode, keys ports.KeySource, p ports.Provider) *Switch {
	return &Switch{mode: mode, keys: keys, api: p, mock: p}
}
