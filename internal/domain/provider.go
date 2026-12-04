package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// ProviderMode is which model backend answers.
type ProviderMode uint8

// Provider modes. There is no fallback between them: without a key the
// wandersim mode fails every call loudly, and the mock answers only when
// it is chosen explicitly (docs/adr/0008).
const (
	// ProviderWandersim always uses the wandersim API, the default; with
	// no API key every call fails with ports.ErrNoAPIKey.
	ProviderWandersim ProviderMode = iota
	// ProviderMock always uses the scripted mock provider, for tests,
	// demos and screenshots.
	ProviderMock
)

var providerModes = enum.New[ProviderMode]("provider mode", "wandersim", "mock")

func (m ProviderMode) String() string                { return providerModes.Name(m) }
func (m ProviderMode) Valid() bool                   { return providerModes.Valid(m) }
func (m ProviderMode) MarshalText() ([]byte, error)  { return []byte(m.String()), nil }
func (m *ProviderMode) UnmarshalText(b []byte) error { return providerModes.Unmarshal(m, b) }

// ProviderModes lists every provider mode, in order.
func ProviderModes() []ProviderMode { return providerModes.All() }
