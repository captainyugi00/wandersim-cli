```
> wandersim▮
```

# wandersim-cli

`// agentic coding, in your terminal`

The command-line agent for [wandersim](https://wandersim.lol): one binary, a
resource-bounded Go middleware under every agent, and layered agent swarms that
slice a task into small, self-verified steps.

> Status: the shell and middleware run end to end against the wandersim
> API. You need an API key: without one, nothing runs.

## API key

The first run needs a key. Until one is set, the shell says so in red
and every prompt fails with a card pointing at `/login`; nothing is
sent, and no fake answer stands in.

Create a key on [wandersim.lol](https://wandersim.lol), then run
`/login` in the CLI and paste it: the key is checked with the API and
saved to `~/.wandersim/api_key`, readable by you only. `/logout`
forgets it. Or put it in the environment, which wins over a saved key:

```sh
export WANDERSIM_API_KEY=ws_...         # macOS, Linux
$env:WANDERSIM_API_KEY = "ws_..."       # Windows PowerShell
```

The key is read on every model call, never logged and never stored in
the config, so `/login` works from the next prompt without a restart.
`wandersim doctor` fails while no key is set. Settings
(`WANDERSIM_API__<KEY>` or `api` in `~/.wandersim/config.json`):
`api.provider` is `wandersim` (default) or `mock`, scripted answers for
tests, demos and screenshots, marked MOCK on screen and never used
unless you set it (the old `auto` value is refused at load:
[ADR 0008](docs/adr/0008-no-key-fails-loudly.md)); `api.max_concurrent` (default 8, the
account limit) bounds requests in flight across every agent;
`api.max_tokens` caps one answer. Networking runs through a Python
sidecar that [`wandersim setup`](#the-network-sidecar) installs for you.

## Install

One command installs (or upgrades) the latest release. No `sudo`, no
admin rights: the installers download the archive for your OS and CPU,
verify its SHA-256 against the release's `checksums.txt` (and its cosign
signature when `cosign` is installed), put `wandersim` in a user
directory, run [`wandersim setup`](#the-network-sidecar) and finish with
`wandersim --version`.

**macOS and Linux** (installs to `~/.local/bin`):

```sh
curl -fsSL https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.sh | sh
```

**Windows** (PowerShell; installs to `%LOCALAPPDATA%\Programs\wandersim`
and adds it to your user `PATH`):

```powershell
irm https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.ps1 | iex
```

Options, as environment variables (or flags for `sh -s --` / script
parameters):

| variable | flag | default |
| --- | --- | --- |
| `INSTALL_WANDERSIM_VERSION` | `--version` / `-Version` | latest release |
| `INSTALL_WANDERSIM_DIR` | `--dir` / `-Dir` | `~/.local/bin`, `%LOCALAPPDATA%\Programs\wandersim` |
| `INSTALL_WANDERSIM_NO_SETUP=1` | `--no-setup` / `-NoSetup` | run `wandersim setup` |
| `INSTALL_WANDERSIM_NO_PATH=1` | `-NoPath` (Windows) | add the directory to the user `PATH` |

```sh
curl -fsSL https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.sh | sh -s -- --version v0.1.0
```

Every release also carries the installers it shipped with
(`https://github.com/captainyugi00/wandersim-cli/releases/download/vX.Y.Z/install.sh`).

### Package managers

Homebrew (`brew install captainyugi00/tap/wandersim`), Scoop
(`scoop bucket add wandersim https://github.com/captainyugi00/scoop-bucket`,
then `scoop install wandersim`) and winget
(`winget install captainyugi00.wandersim`) are wired into the release
and go live once their repositories exist; [docs/releasing.md](docs/releasing.md)
tracks them. Until then use the one-liners above. After a package
manager install, run `wandersim setup` once.

### Manual download

Download the archive for your OS and architecture from
[GitHub Releases](https://github.com/captainyugi00/wandersim-cli/releases)
together with `checksums.txt`, check it, unpack it and put `wandersim` on
your `PATH`:

```sh
sha256sum --ignore-missing -c checksums.txt          # Linux
shasum -a 256 --ignore-missing -c checksums.txt      # macOS
```

```powershell
(Get-FileHash wandersim_<version>_windows_amd64.zip -Algorithm SHA256).Hash   # compare with checksums.txt
```

`wandersim --version` prints the release tag. Then run `wandersim setup`
(see below).

### The network sidecar

Every request goes through a small Python sidecar running
[wreq](https://pypi.org/project/wreq/) ([ADR 0002](docs/adr/0002-wreq-sidecar-transport.md)).
You do not install it yourself: `wandersim setup` (run by the
installers, and by the shell in the background on first start) creates
a private environment under `~/.wandersim/python` and installs a pinned,
hash-checked wreq into it. It uses [uv](https://docs.astral.sh/uv/) when
uv is installed (uv can fetch Python itself), otherwise Python 3.12+
from your `PATH` ([ADR 0007](docs/adr/0007-sidecar-bootstrap.md)). If
you have neither:

| OS | install one, then run `wandersim setup` |
| --- | --- |
| Windows | `winget install astral-sh.uv` or `winget install Python.Python.3.12` |
| macOS | `brew install uv` or `brew install python@3.12` |
| Linux | `curl -LsSf https://astral.sh/uv/install.sh \| sh`, or Python 3.12+ with venv (`sudo apt install python3 python3-venv`) |

A Python that already has wreq 0.13 (`transport.python`) is used as is;
set `transport.bootstrap.enabled` to `false` to never create the private
environment.

### The browser

Agents browse through [obscura](https://github.com/h4ckf0r0day/obscura)
([ADR 0005](docs/adr/0005-browser-automation-through-obscura.md)).
`wandersim setup` installs a pinned obscura release, downloaded through
the sidecar and checked against its SHA-256 before it is unpacked, under
`~/.wandersim/bin/obscura-<version>-<variant>/`; it never changes your
`PATH`. An obscura named by `browser.obscura` or found on `PATH` wins.
`browser.variant` picks the build (`plain`, `no-render`, `stealth`,
`no-render-stealth`), and `browser.provision: false` turns the install
off. Without obscura the browser tools are not offered to the model.

### Check the install

```sh
wandersim doctor
```

prints one line per check (version and update status, Python, wreq, a
real sidecar handshake, obscura for the browser tools, the API key in
redacted form, the state directory) with a hint for anything to fix,
and exits non-zero if a required check fails.

Then set your [API key](#api-key): until you do, the API key check
fails (with `api.provider` set to `mock` it only warns that answers are
scripted). `wandersim doctor` shows the key redacted, never the key
itself.

### Verify a release

`checksums.txt` is signed keyless with [cosign](https://docs.sigstore.dev/)
by the release workflow, and every archive has a build provenance
attestation. With the archive, `checksums.txt` and
`checksums.txt.sigstore.json` from the same release in one directory:

```sh
# the checksums file was signed by this repository's release workflow
cosign verify-blob   --bundle checksums.txt.sigstore.json   --certificate-identity "https://github.com/captainyugi00/wandersim-cli/.github/workflows/release.yml@refs/heads/main"   --certificate-oidc-issuer https://token.actions.githubusercontent.com   checksums.txt

# the archive matches it
sha256sum --ignore-missing -c checksums.txt

# the archive was built by that workflow from this repository
gh attestation verify wandersim_<version>_<os>_<arch>.tar.gz -R captainyugi00/wandersim-cli
```

### Updates

Release builds check GitHub Releases for a newer version in the
background (at most once a day) and show a hint in the status bar.

```sh
wandersim update --check      # check now
wandersim update              # download, verify (sha-256 against checksums.txt) and install the newest release
wandersim update --rollback   # restore the version the last update replaced
```

`/update` does the same inside the shell, with a live progress panel.
The new version runs from the next start. Settings in
`~/.wandersim/config.json` (or `WANDERSIM_UPDATE__<KEY>`):
`update.policy` is `notify` (default), `off` (never check) or `auto`
(also install in the background); `update.channel` is `stable` or
`prerelease`. If the binary sits in a directory you cannot write to,
run the update with the rights to replace it, or reinstall by hand.

## Build

```sh
make build      # ./bin/wandersim
make run        # build and start
make check      # lint + race tests (what CI runs)
```

Requires Go (see `go.mod`) and, for networking, uv or Python 3.12+
(`wandersim setup` installs wreq).

## Use

Run `wandersim` to open the shell. Type a prompt and press `enter`; use
`shift+enter` for a new line. Answers stream token by token.

| key | does |
|---|---|
| `ctrl+t` | show or hide model thinking (click a thinking header to toggle one turn) |
| `esc` | interrupt the running answer |
| `enter` while an answer runs | queue the message; queued messages go one by one when it ends |
| `ctrl+enter` (or `alt+enter`) | interrupt the answer and send the prompt now, ahead of the queue |
| `up` on an empty prompt | take back the last queued message to edit it |
| `ctrl+x` / `alt+x` | drop the last queued message / clear the queue |
| `ctrl+r` | retry after a failed answer |
| `pgup` / `pgdown`, wheel | scroll; `ctrl+end` follows new output again |
| `up` / `down` | recall earlier prompts (once the queue is empty); `down` past the draft moves into the thread list under the prompt |
| `ctrl+o` | open or fold the latest tool call's output (the selected command's in the thread list); long output opens in a pager, `esc` closes it |
| `alt+p` | show or hide the live page view while agents browse |
| `ctrl+pgup` / `ctrl+pgdown` | step back and forward through the pages they saw |
| `ctrl+a` | open `/agents`: every agent live; watch one and talk to it (`home` moves to the line's start) |
| `ctrl+s` | open `/status`: every setting in effect and where it came from |
| `ctrl+g` | send a turn that follows a run (a `wait_run`, or a sub-agent's swarm) to the background: the turn ends, the run goes on and its report reaches the agent as a message |
| `alt+w` | hide or show the running swarm's world above the prompt |
| `s` (in `/workflows`) | open the swarm selector when several swarms run |
| `shift+tab` | open `/permissions`, which changes the permission mode the mode line shows |
| `up` / `down` / `enter` in the thread list | move through `main`, the agents and their commands; `enter` opens one; `esc` or typing returns to the prompt |
| `ctrl+k` | in the thread list, stop the selected command (press twice) |
| `ctrl+c` | quit |

### Swarms

The agent decides when a task is worth other agents: no keyword starts
them. Ask for one in your own words ("use a swarm to map this repo"),
or let it judge. It has two tools: `swarm` plans a task into layers of
parallel steps, each run and checked by its own agent; `agent` starts a
single sub-agent for a side task. With `swarm.ask_first` (the default)
a card asks you first: `enter` starts the proposed number of agents,
digits or `left`/`right` change it, `esc` declines and the agent carries
on alone. Writing agents work in git worktrees; their verified work is
merged onto one branch, and your checkout is not touched until you say
so. When the run ends a card offers the next step: apply it now, review
it in `/diff`, or keep the branch for `/merge` (`swarm.apply`: `ask`,
`auto` or `never`). `/merge [run]` merges a run's branch into your
current branch, refusing a dirty tree or a conflict rather than forcing
anything. The agent gets the run's report back (each step's answer, the
checks, the branch, what you chose) and can sum it up or follow up. `swarm.max_runs`,
`swarm.max_agents` and `api.max_concurrent` bound the work;
`swarm.nesting` (default 0) lets sub-agents start agents of their own.
Runs go on beside the conversation: the tool returns once the run
starts, so you keep talking to the agent while it works. When a run
ends, its report wakes the agent (`swarm.wake_on_report`), which tells
you what came of it; ask it to wait and it calls `wait_run`, which your
next message interrupts. While a run is active its world shows above
the prompt (`alt+w` hides it; `ui.world_panel`). Watch them with the
dock, `/workflows`, `/agents` and `/world`.

Bindings live in `internal/assets/data/keymap.json`. Settings go in
`~/.wandersim/config.json`, or `WANDERSIM_<SECTION>__<KEY>` environment
variables (for example `WANDERSIM_UI__THEME=forest`).

## Layout

```
cmd/wandersim/        entry point; calls the composition root
internal/app/         composition root: the only place concrete types are wired
internal/buildinfo/   version metadata stamped at link time
```

More packages land with their issues; see the epics on the
[issue tracker](https://github.com/captainyugi00/wandersim-cli/issues?q=label%3Aepic).

## Docs

- [AGENTS.md](AGENTS.md): working rules for agents and humans
- [CONTRIBUTING.md](CONTRIBUTING.md): GitHub flow and coding standards
- [docs/](docs/README.md): architecture, brand, performance, commands, releasing, ADRs
- [CHANGELOG.md](CHANGELOG.md) · [SECURITY.md](SECURITY.md) · [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)

## License

See [LICENSE](LICENSE).
