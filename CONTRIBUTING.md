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
   lint, sidecar tests, the real-obscura browser test, the resource
   budget, and the flow check.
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

## Releases

Releases are cut from `main` by the `release` workflow; nobody tags by
hand.

```
squash merges ──► release PR (release-please) ──► merge ──► tag vX.Y.Z
                                                         ──► GitHub Release
                                                         ──► GoReleaser assets
```

1. **release-please** watches `main` and keeps one release PR open,
   titled `chore(main): release X.Y.Z`. It bumps the version in
   `.release-please-manifest.json` and prepends the commits since the last
   release to `CHANGELOG.md`.
2. **Versions** follow [SemVer](https://semver.org/) from the commit
   types. While the version is below 1.0.0: `feat` bumps the minor
   version, `fix`, `perf`, `refactor` and `revert` bump the patch, and a breaking change
   (`feat!:` or a `BREAKING CHANGE:` footer) also bumps the minor and is
   listed under its own heading. From 1.0.0 on, breaking changes bump the
   major. `docs`, `test`, `ci`, `build`, `chore` and `style` release
   nothing on their own and are hidden from the changelog.
3. **Merging the release PR** tags `vX.Y.Z` and publishes the GitHub
   Release with the generated notes. In the same run, GoReleaser builds
   `wandersim_<version>_<os>_<arch>` archives (`.tar.gz`, `.zip` on
   Windows) for linux, darwin and windows on amd64 and arm64, uploads them
   with `checksums.txt` (SHA-256), and the run attests build provenance
   for every archive (`gh attestation verify <archive> -R
   captainyugi00/wandersim-cli`).
4. **Signing:** GoReleaser signs `checksums.txt` with cosign keyless
   (Sigstore, through the job's GitHub OIDC token, so there is no key to
   keep) and uploads the bundle as `checksums.txt.sigstore.json`. The
   README's "Verify a release" shows the commands. The self-updater
   checks archives against `checksums.txt` but does not verify the
   signature yet: that needs a Sigstore verifier in Go
   (`sigstore-go`, with its TUF trust root), a large dependency for one
   check. Until then, `wandersim update` trusts `checksums.txt` as served
   by GitHub Releases over TLS.
5. **Version stamping:** GoReleaser links the tag into
   `internal/buildinfo` with `-ldflags -X`, as `make build` does with
   `git describe`. `wandersim --version` on a released binary prints the
   tag.

Configuration: `release-please-config.json`,
`.release-please-manifest.json`, `.goreleaser.yaml` and
`.github/workflows/release.yml`. CI's `release config` job builds a
GoReleaser snapshot on every PR and checks the stamped version. To rebuild
the assets of an existing tag, run the `release` workflow by hand with
that tag.

### CI on the release PR

GitHub does not run workflows for pull requests opened or updated with
the workflow's own `GITHUB_TOKEN`, so a release PR made that way shows no
real checks (they stay pending or `action_required`). The `release`
workflow therefore passes release-please
`secrets.RELEASE_PLEASE_TOKEN || secrets.GITHUB_TOKEN`: with the secret
set, the release PR is opened by another identity and gets the full CI.
Either works:

- **Fine-grained personal access token**, scoped to this repository only,
  with Contents: read and write, Pull requests: read and write and
  Issues: read and write (release-please labels its PR). Simple, but tied
  to one account and it expires.
- **GitHub App** installed on this repository with the same permissions,
  its token minted per run by `actions/create-github-app-token` (would
  need the app ID and private key as secrets and a step before
  release-please). Not tied to a person; more setup.

Store it as the repository secret `RELEASE_PLEASE_TOKEN`. Without it,
release-please still works, and the checks can be run on the release PR
by pushing an empty commit to its branch with your own credentials.

The workflow uses only the default `GITHUB_TOKEN`. For release-please to
open its PR, the repository setting *Actions → General → Allow GitHub
Actions to create and approve pull requests* must be on. PRs opened with
`GITHUB_TOKEN` do not trigger CI; close and reopen the release PR (or push
to it) to run checks before merging. The flow check skips
`release-please--*` branches.

## Reporting security issues

See [SECURITY.md](SECURITY.md). Do not open public issues for
vulnerabilities.
