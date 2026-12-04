# AGENTS.md

Guide for coding agents (and humans) working in this repository. This file
is canonical; `CLAUDE.md` imports it.

## What this is

`wandersim` is an agentic coding CLI for [wandersim.lol](https://wandersim.lol):
a Go + Bubble Tea terminal app with an in-process Go middleware that bounds
and measures every agent action, and a layered agent swarm for multi-step
coding tasks. All HTTP goes through a shared `wreq` Python sidecar. The
wandersim API (OpenAI-compatible, `internal/adapters/wandersim`) answers
with a key (`/login`, or `WANDERSIM_API_KEY`); without one every turn fails
loudly with an error card, never falling back to the mock (docs/adr/0008).
The scripted mock provider runs only with `api.provider: "mock"`, shown as
MOCK on screen. Every mode-dependent component (provider, swarm planner)
comes from its mode's backend in `internal/app/backends.go`
(docs/adr/0009): with the API, swarms are planned by the model, and
nothing scripted can answer. Tests never need a key: they set the mock
explicitly (`mockConfig()` in `internal/app`).

## Commands

```sh
make build         # ./bin/wandersim
make test          # go test ./...
make race          # with the race detector
make lint          # golangci-lint (includes depguard layering rules)
make fmt           # gofumpt + goimports
make check         # lint + race: run before every push
make bench         # resource benchmarks
make sidecar-test  # python -m pytest -q sidecar
go test ./... -update   # regenerate golden files after an intended UI change
```

## Layout

```
cmd/wandersim/          entry point → internal/app.Run
internal/app/           composition root: the ONLY place concrete types are wired
internal/domain/        typed IDs, messages, events, enums; imports nothing internal
internal/ports/         interfaces to the outside world (Provider, Transport, Store)
internal/config/        typed Config + embedded defaults.json, layered loading
internal/assets/data/   embedded content: themes, glyphs, sprites, fixtures
internal/mw/            middleware: governor, fsbroker, bus, meter, session
internal/adapters/      port implementations: mock provider, wreq transport, disk store
internal/brand/         themes, component kit, wordmark, pixel renderer
internal/commands/      slash-command framework and built-in commands
internal/swarm/         spawn tools, consent, layered planner, executor, verifiers, world
internal/tui/           Bubble Tea root model and panes
sidecar/                wreq_sidecar Python package
docs/                   architecture, brand, performance, commands, ADRs
```

Packages appear as their issues land; the layout above is the target.

## Rules that are not optional

1. **Layering** (docs/adr/0001): dependencies point inward,
   `domain ← ports ← mw/adapters ← brand/commands/swarm/tui ← app`.
   depguard fails the build on violations. Never import an adapter outside
   `internal/app`.
2. **No hardcoding** (docs/adr/0003): tunables go in `config.Config` with
   defaults in `internal/config/defaults.json`. Content (colors, glyphs,
   sprites, catalogues, lexicons) goes in `internal/assets/data`. Never
   write a hex color, frame rate, limit or model name as a Go literal.
3. **No hardwiring** (docs/adr/0004): extensible sets use
   `registry.Registry`; registration happens in `internal/app`, never in
   `init()`.
4. **No duplication:** extract shared code. `dupl` and `goconst` enforce
   this.
5. **Types:** distinct named types for IDs; typed enums with exhaustive
   switches; sealed interfaces for sum types (chunks, events).
6. **Resources:** goroutines, buffers, file handles and network calls go
   through `internal/mw`. Every package that starts goroutines uses
   `goleak.VerifyTestMain`. Sessions are stateless: all state is the
   immutable config plus the on-disk transcript.
7. **Brand:** match the live site (docs/brand.md). The default theme is
   monochrome; color comes from themes, never from component code.
8. **Browser** (docs/adr/0005): pages are driven only through obscura
   over CDP. Google webdrivers (chromedp, Selenium, Playwright, rod) are
   banned in every package; depguard fails the build if one is imported.

## Workflow

Follow [CONTRIBUTING.md](CONTRIBUTING.md) exactly:

- issue → branch `<type>/<issue-no>-<slug>` from `main`
- Conventional Commits, `Closes #<issue>` in the body
- PR with the template, CI green, then squash merge
- Commits end with the agent's attribution trailer when an agent wrote them

The `flow` workflow rejects PRs that break these conventions.

## Testing conventions

- Table-driven unit tests next to the code.
- Views: golden files in `testdata/`, compared byte for byte, rendered
  with a fixed theme and width.
- Concurrency: `-race` always; `goleak` in every package with goroutines.
- Performance claims need a benchmark (`Benchmark*`) and a number in
  docs/performance.md.

## Gotchas

- Windows is a first-class target: use `filepath`, not `path`, for
  files, and keep golden files LF (`.gitattributes` enforces this).
- Bubble Tea `View()` must be pure. Animation advances only on tick
  messages, and ticks stop when nothing animates.
- The sidecar is optional at dev time: without Python + `wreq` installed,
  `WANDERSIM_API__PROVIDER=mock` still runs the full UI on the mock.
