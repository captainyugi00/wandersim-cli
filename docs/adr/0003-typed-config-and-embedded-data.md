# 0003 · Typed config and embedded data instead of literals

- Status: accepted
- Date: 2026-12-03
- Issue: #5

## Context

The brief forbids hardcoding. A CLI still needs defaults: frame rates,
worker counts, palettes, sprite pixels, glyph ramps, the model catalogue
for the mock provider.

## Decision

- **Behaviour tunables** (limits, timeouts, thresholds, frame rates) are
  fields of the typed `config.Config`. Defaults live in
  `internal/config/defaults.json` (embedded), merged in order:
  defaults < user (`~/.wandersim/settings.json`) < project
  (`.wandersim/settings.json`) < environment (`WANDERSIM_*`) < flags.
  The merged config is validated once and then passed as an immutable
  value.
- **Content** (palettes, glyph ramps, sprites and tiles, mock catalogue and
  scripts, intent lexicon) lives in `internal/assets/data/**` as JSON,
  embedded with `go:embed` and decoded into typed structs at startup.
- Go code keeps only named, typed constants for protocol facts that never
  vary (frame header sizes, enum values).

## Consequences

- Themes, sprites and the catalogue change without touching Go code.
- One decode-and-validate step per data file. Malformed data fails at
  startup and in tests, never mid-session.
- `mnd` and `goconst` flag stray literals in review.
