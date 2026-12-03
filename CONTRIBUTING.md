# Contributing

`// how work moves through this repo`

Every change, from a typo to a feature, follows the same GitHub flow. CI
rejects pull requests that do not.

## The flow

```
issue ──► branch ──► commits ──► pull request ──► CI green ──► squash merge
```

1. **Issue first.** Every change has an issue. Larger work is an issue
   labelled `epic` whose sub-issues are the units of work.
2. **Branch** from `main` named `<type>/<issue-no>-<slug>`:

   ```
   feat/23-command-palette
   fix/112-caret-blink-on-resize
   docs/46-agent-guides
   ```

3. **Commit** with [Conventional Commits](https://www.conventionalcommits.org/):

   ```
   <type>(<scope>): <lowercase imperative subject>

   <body: what and why, wrapped at 72>

   Closes #<issue>
   ```

   | type | use for |
   |---|---|
   | `feat` | new capability |
   | `fix` | bug fix |
   | `perf` | resource or speed improvement |
   | `refactor` | change without behaviour change |
   | `test` | tests only |
   | `docs` | documentation only |
   | `ci` / `build` / `chore` | pipeline, build, housekeeping |

   Scopes follow the package: `mw`, `governor`, `fsbroker`, `bus`,
   `transport`, `brand`, `tui`, `commands`, `swarm`, `config`, `scaffold`.

4. **Pull request** using the template. The title is the squash-commit
   title, so it follows the same format. The body must contain
   `Closes #<issue>` for the issue in the branch name.
5. **CI must be green**: build and race tests on Linux, Windows and macOS,
   lint, sidecar tests, the resource budget, and the flow check.
6. **Squash merge** and delete the branch. The issue closes automatically,
   and the epic's checklist is ticked.

## Coding standards

These are enforced in review and, where possible, by linters.

- **No hardcoding.** Tunables live in the typed config (`internal/config`)
  with defaults in embedded data. Visual data (palettes, sprites, glyph
  sets) and catalogues live in embedded data files under
  `internal/assets/data`, never as literals in Go. Remaining constants are
  named and typed. `mnd` and `goconst` flag the rest.
- **No hardwiring.** Packages depend on interfaces (`internal/ports` and
  package-local interfaces), never on another package's concrete type.
  Implementations are chosen in exactly one place: `internal/app`, the
  composition root. Extensible sets (commands, themes, verifiers,
  providers) use registries.
- **No duplication.** Shared behaviour gets one home. `dupl` fails the
  build on copy-paste.
- **Types over strings.** IDs are distinct named types (`domain.SessionID`,
  `domain.AgentID`, ...). Closed sets are typed enums that `exhaustive`
  checks. Sum types are sealed interfaces.
- **Layering.** Dependencies point inward:
  `domain ← ports ← mw / adapters ← tui / commands / swarm ← app`.
  See [docs/adr](docs/adr). `depguard` enforces it.
- **Resources are budgeted.** Anything that spawns goroutines, holds
  buffers or opens files goes through the middleware (`internal/mw`), which
  bounds and measures it. Every package with goroutines runs `goleak` in
  its tests.
- **Tests.** Unit tests next to the code. Views use golden files
  (`testdata/*.golden`, update with `go test ./... -update`). Benchmarks
  for anything on a hot path.

## Local checks

```sh
make fmt     # format
make check   # lint + race tests: run before every push
make bench   # resource numbers
```

## Reporting security issues

See [SECURITY.md](SECURITY.md). Do not open public issues for
vulnerabilities.
