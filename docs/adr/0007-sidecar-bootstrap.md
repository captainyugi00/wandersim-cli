# 0007 · The CLI provisions the sidecar's Python itself

- Status: accepted
- Date: 2026-12-04
- Issue: #163

## Context

ADR 0002 sends all HTTP through a wreq Python sidecar, so a working CLI
needs Python 3.12+ with the `wreq` package. Asking every user to install
the right package into the right interpreter makes installing
`wandersim` several steps, with plenty of ways to get it wrong (no
`python` on PATH on macOS, the Microsoft Store alias on Windows, Debian
without `python3-venv`, a system Python that refuses `pip install`).

## Decision

- The CLI owns a private virtual environment for the sidecar, under the
  state directory (`transport.bootstrap.dir`, default
  `~/.wandersim/python/<hash>`), named by the hash of the sidecar's
  requirements so a new pin gets a new environment.
- `sidecar/requirements.txt` pins wreq to one version with the SHA-256 of
  every wheel and sdist on PyPI; it is embedded in the binary and
  installed with `--require-hashes`.
- `internal/adapters/pyenv` builds it: with `uv` when it is on PATH (uv
  can fetch a Python of its own), otherwise with the first Python found
  (`transport.python`, then `transport.bootstrap.candidates`) through
  `python -m venv` and pip. It builds in a temporary directory, verifies
  the import, writes a marker, and renames the directory into place, so a
  half-built environment is never used and two CLIs can race safely.
  Cancelling kills the child processes and removes the partial build.
- The sidecar runs on the private environment when it is ready, and on
  `transport.python` otherwise. The interpreter is picked at every
  sidecar start, so an environment finished while the shell runs is used
  from the next start.
- `wandersim setup` provisions it in the foreground with one line per
  stage; the installers run it, so the first launch is instant. The
  interactive shell also provisions it in the background, on the
  governor's net ration, when the configured Python lacks wreq; the
  status bar shows the stage.
- `wandersim doctor` reports Python, wreq and a real sidecar handshake,
  with per-OS hints (`internal/assets/data/doctor.json`) when Python is
  missing.
- `transport.bootstrap.enabled: false` turns all of this off; the sidecar
  then runs on `transport.python` as is.

### Setup also installs obscura (amended for #208)

Once the sidecar works, `wandersim setup` (and the shell's background
provisioning, after the Python step) installs the browser the same way
(ADR 0005): one pinned obscura release, whose asset names and SHA-256
are data (`internal/assets/data/obscura.json`), downloaded through the
sidecar, verified before it is unpacked, and renamed into
`<state>/bin/obscura-<version>-<variant>/` once complete. It runs only
when neither `browser.obscura` nor `PATH` has obscura, never at call
time, and `browser.provision: false` turns it off. Unlike the Python
step it is not an exception to ADR 0002: the sidecar is up by then, so
the download goes through it. `wandersim doctor` reports obscura's
version and path, with `run wandersim setup` as the fix.

## The exception to ADR 0002

Provisioning runs `uv` or `pip` as child processes, and they download
from PyPI themselves: the one place the CLI reaches the network without
the sidecar. It cannot be otherwise, because what is being installed is
the sidecar's own dependency. The exception is bounded: it only runs the
pinned, hash-checked requirements, only through `internal/adapters/pyenv`,
and every other request still goes through the sidecar. The one-line
installers (`scripts/install.sh`, `scripts/install.ps1`) also download
with curl, wget or PowerShell, before any `wandersim` binary exists.

## Consequences

- A machine with uv, or with any Python 3.12+, gets a working sidecar
  with no manual `pip install`.
- About 30 MB of disk for the environment; environments for older pins
  are pruned after a new one is built.
- Bumping wreq means regenerating `sidecar/requirements.txt` (see its
  header); CI installs it with `--require-hashes` on all three OSes.
