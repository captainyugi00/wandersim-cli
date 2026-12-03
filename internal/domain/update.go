package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// UpdateChannel is which releases an update check considers.
type UpdateChannel uint8

// Update channels.
const (
	// ChannelStable considers only full releases.
	ChannelStable UpdateChannel = iota
	// ChannelPrerelease also considers release candidates and betas.
	ChannelPrerelease
)

var updateChannels = enum.New[UpdateChannel]("update channel", "stable", "prerelease")

func (c UpdateChannel) String() string                { return updateChannels.Name(c) }
func (c UpdateChannel) Valid() bool                   { return updateChannels.Valid(c) }
func (c UpdateChannel) MarshalText() ([]byte, error)  { return []byte(c.String()), nil }
func (c *UpdateChannel) UnmarshalText(b []byte) error { return updateChannels.Unmarshal(c, b) }

// UpdatePolicy is what the CLI does about new releases.
type UpdatePolicy uint8

// Update policies.
const (
	// PolicyOff never checks.
	PolicyOff UpdatePolicy = iota
	// PolicyNotify checks in the background and says when one is out.
	PolicyNotify
)

var updatePolicies = enum.New[UpdatePolicy]("update policy", "off", "notify")

func (p UpdatePolicy) String() string                { return updatePolicies.Name(p) }
func (p UpdatePolicy) Valid() bool                   { return updatePolicies.Valid(p) }
func (p UpdatePolicy) MarshalText() ([]byte, error)  { return []byte(p.String()), nil }
func (p *UpdatePolicy) UnmarshalText(b []byte) error { return updatePolicies.Unmarshal(p, b) }
