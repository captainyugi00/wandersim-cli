package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// ProviderMode is which model backend answers.
type ProviderMode uint8

// Provider modes.
const (
	// ProviderAuto uses the wandersim API while an API key is set and the
	// mock provider otherwise, deciding again on every call.
	ProviderAuto ProviderMode = iota
	// ProviderWandersim always uses the wandersim API; calls fail without
	// a key.
	ProviderWandersim
	// ProviderMock always uses the scripted mock provider.
	ProviderMock
)

var providerModes = enum.New[ProviderMode]("provider mode", "auto", "wandersim", "mock")

func (m ProviderMode) String() string                { return providerModes.Name(m) }
func (m ProviderMode) Valid() bool                   { return providerModes.Valid(m) }
func (m ProviderMode) MarshalText() ([]byte, error)  { return []byte(m.String()), nil }
func (m *ProviderMode) UnmarshalText(b []byte) error { return providerModes.Unmarshal(m, b) }
