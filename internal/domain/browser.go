package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// BrowserVariant is which obscura build `wandersim setup` installs
// (browser.variant; docs/adr/0005).
type BrowserVariant uint8

// obscura builds.
const (
	// VariantPlain renders pages (screenshots, the live page view).
	VariantPlain BrowserVariant = iota
	// VariantNoRender leaves rendering out: smaller, no screenshots.
	VariantNoRender
	// VariantStealth adds TLS impersonation and tracker blocking.
	VariantStealth
	// VariantNoRenderStealth is both.
	VariantNoRenderStealth
)

var browserVariants = enum.New[BrowserVariant]("browser variant", "plain", "no-render", "stealth", "no-render-stealth")

func (v BrowserVariant) String() string                { return browserVariants.Name(v) }
func (v BrowserVariant) Valid() bool                   { return browserVariants.Valid(v) }
func (v BrowserVariant) MarshalText() ([]byte, error)  { return []byte(v.String()), nil }
func (v *BrowserVariant) UnmarshalText(b []byte) error { return browserVariants.Unmarshal(v, b) }

// BrowserVariants lists every variant.
func BrowserVariants() []BrowserVariant { return browserVariants.All() }

// BrowserStage is one step of installing obscura.
type BrowserStage uint8

// Browser install stages, in order.
const (
	// BrowserDownload fetches the pinned release archive.
	BrowserDownload BrowserStage = iota
	// BrowserVerify checks its SHA-256 against the pinned value.
	BrowserVerify
	// BrowserUnpack unpacks the expected files into place.
	BrowserUnpack
	// BrowserDone means obscura is installed.
	BrowserDone
)

var browserStages = enum.New[BrowserStage]("browser stage", "download", "verify", "unpack", "done")

func (s BrowserStage) String() string { return browserStages.Name(s) }

// Valid reports whether s is a declared stage.
func (s BrowserStage) Valid() bool { return browserStages.Valid(s) }

// BrowserStages lists every stage in order.
func BrowserStages() []BrowserStage { return browserStages.All() }
