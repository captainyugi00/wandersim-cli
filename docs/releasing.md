# Releasing

`// how a merged commit becomes something users install`

The release flow itself (release-please, GoReleaser, signing,
attestations) is in [CONTRIBUTING.md](../CONTRIBUTING.md#releases).
This page covers the install channels a release feeds.

## Install channels

| channel | how users install | what a release does | needs |
| --- | --- | --- | --- |
| one-line installers | `curl -fsSL …/scripts/install.sh \| sh`, `irm …/scripts/install.ps1 \| iex` | attaches `install.sh` and `install.ps1` to the release | nothing |
| GitHub Releases | download an archive and `checksums.txt` | uploads archives, checksums, cosign bundle | nothing |
| Homebrew (macOS, Linux) | `brew install captainyugi00/tap/wandersim` | pushes `Casks/wandersim.rb` to `captainyugi00/homebrew-tap` | repo + `HOMEBREW_TAP_TOKEN` |
| Scoop (Windows) | `scoop bucket add wandersim https://github.com/captainyugi00/scoop-bucket` then `scoop install wandersim` | pushes `wandersim.json` to `captainyugi00/scoop-bucket` | repo + `SCOOP_BUCKET_TOKEN` |
| winget (Windows) | `winget install captainyugi00.wandersim` | pushes manifests to a fork of `microsoft/winget-pkgs` and opens a PR there | fork + `WINGET_PKGS_TOKEN`, and Microsoft's review |

The installers are canonical at
`https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.sh`
(and `install.ps1`): they always install the latest release, so the URL
on `main` stays valid. Each release also carries its own copy at
`https://github.com/captainyugi00/wandersim-cli/releases/download/vX.Y.Z/install.sh`.

## Turning on the package managers

The Homebrew, Scoop and winget sections of `.goreleaser.yaml` are
configured but skip their upload while their token is empty, so a
release never fails for want of one. To turn one on, the repository
owner does the following once; the next release publishes to it.

### Homebrew tap

1. Create the public repository `captainyugi00/homebrew-tap` with a
   README (it must not be empty). GoReleaser writes `Casks/wandersim.rb`.
2. Create a fine-grained personal access token with **Contents: read and
   write** on `captainyugi00/homebrew-tap` only.
3. Add it to `captainyugi00/wandersim-cli` as the Actions secret
   `HOMEBREW_TAP_TOKEN` (Settings → Secrets and variables → Actions).

Users then run `brew install captainyugi00/tap/wandersim`. The cask
removes macOS's quarantine flag on install, because the binaries are
not notarised.

### Scoop bucket

1. Create the public repository `captainyugi00/scoop-bucket` with a
   README.
2. Create a fine-grained token with **Contents: read and write** on it.
3. Add it as the Actions secret `SCOOP_BUCKET_TOKEN`.

### winget

1. Fork `microsoft/winget-pkgs` to `captainyugi00/winget-pkgs`.
2. Create a classic personal access token with the `public_repo` scope
   (GoReleaser pushes a branch to the fork and opens a pull request
   against `microsoft/winget-pkgs`, which a fine-grained token cannot
   do across owners).
3. Add it as the Actions secret `WINGET_PKGS_TOKEN`.

Every release then opens a PR to `microsoft/winget-pkgs`; it ships once
Microsoft's validation and review merge it. The first submission of a
new package identifier gets a manual review.

## Checking a release

After a release, on a clean machine (or the `installers` CI job):

```sh
curl -fsSL https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.sh | sh
wandersim doctor
```

On a machine without an API key, the `api key` check fails and doctor
exits 1 by design; set `WANDERSIM_API_KEY` (or
`WANDERSIM_API__PROVIDER=mock`) to check the rest.
