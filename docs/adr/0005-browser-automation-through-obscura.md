# 0005 · Browser automation through obscura

- Status: accepted
- Date: 2026-12-03
- Issue: #54, part of #53

## Context

Agents need to browse, read and act on web pages the way Claude in
Chrome does. That needs a real JavaScript engine, a DOM and rendering,
not just HTTP. The usual route is a Google webdriver stack (Chrome or
Chromium, ChromeDriver, Selenium, Puppeteer or Playwright browsers).
Those are banned in this project: they are heavy, they download browser
builds behind the user's back, and they tie the CLI to one vendor.

[obscura](https://github.com/h4ckf0r0day/obscura) is a headless browser
written in Rust. It runs JavaScript through V8, renders pages itself
(screenshots, screencasts) and serves the Chrome DevTools Protocol (CDP)
over a WebSocket. It needs no Chrome, Node.js or webdriver.

## Decision

### obscura is the only browser engine

- The CLI drives pages only through an `obscura serve` process.
- No Go module that drives or downloads a Google browser may be
  imported, in any package, tests included. `depguard` enforces this
  with a rule that applies to every file (`$all`) and denies:
  `github.com/chromedp`, `github.com/tebeka/selenium`,
  `github.com/playwright-community/playwright-go`, `github.com/go-rod`
  (its launcher downloads Chromium), `github.com/sclevine/agouti` and
  `github.com/fedesog/webdriver`.

### One shared process, never fetched at call time

- One `obscura serve` process serves every agent, like the wreq sidecar
  (ADR 0002). It starts lazily on the first browser call, exits after an
  idle timeout, restarts on the next call if it crashed, and is stopped
  when the CLI exits.
- The binary is found at `browser.obscura` in the config, else as
  `obscura` on `PATH`, else as the release `wandersim setup` installed
  (below). A browser call never downloads anything: if none of the three
  exists, the browser tools are not offered at all (see "The model knows
  whether it can browse").
- It binds `127.0.0.1` only, on a free port from the configured range.
  Each start gets a random `OBSCURA_CDP_TOKEN`, sent as a bearer token,
  so other local processes cannot attach to the agents' pages.
- The binary path, port range and timeouts are config fields
  (ADR 0003).

### Setup installs a pinned, verified release (amended for #208)

The first version of this ADR said the CLI never installs obscura. In
practice that left a normal machine without a browser and the model
calling tools that could not work. It is amended:

- `wandersim setup`, which the installers run, installs obscura when
  none is found, next to the sidecar's Python (ADR 0007). The shell does
  the same in the background on first start, on the governor's `net`
  ration, with the stage on the status bar.
- Only one pinned release can be installed:
  `internal/assets/data/obscura.json` holds its version, the asset name
  of every platform and variant (`browser.variant`: `plain`,
  `no-render`, `stealth`, `no-render-stealth`) and each asset's SHA-256,
  copied from the release's `SHA256SUMS`. Bumping obscura is a data
  change reviewed like any other.
- The archive is downloaded through the wreq sidecar, like every other
  request the CLI makes, and its SHA-256 is checked against the pinned
  value before anything is unpacked. A mismatch deletes the download and
  fails.
- Unpacking takes only the files the platform's entry lists (the binary,
  its worker, runtime libraries on Windows) as regular files; any entry
  with an absolute path, a `..`, a backslash or a drive letter fails the
  install, and so does a link in place of an expected file or a file
  listed twice. The files go into a build directory that
  is renamed to `<state>/bin/obscura-<version>-<variant>/` once
  complete, so re-runs are idempotent and a half-built install is never
  used. `PATH` is never touched.
- A platform the release does not cover gets a clear message and no
  browser.
- `browser.provision: false` opts out: nothing is downloaded, and only
  `browser.obscura`, `PATH` or a release installed earlier count.

### The model knows whether it can browse

Availability is decided at session start from the file system (no
process runs), and again when the background install finishes. While
obscura is missing, the `browser_*` tools are removed from every agent's
tool list, the runtime manual leaves browsing out and says the user can
run `wandersim setup`, and the environment block says
`Browser: not installed`. Once it is there the same session offers the
tools, and the environment block names the version.

### CDP over a loopback WebSocket, without net/http

- `ports.Browser` is the port: tabs, navigate, evaluate, screenshot,
  input, console and network. Only `internal/app` knows obscura exists.
- The adapter speaks CDP through a small WebSocket client (RFC 6455)
  written in the repository on top of a raw TCP connection. It uses
  neither `net/http` nor a third-party WebSocket module, and refuses
  any address that is not loopback.
- Requests and responses match by id. Events fan out to subscribers.
  Each tab is a flattened CDP session (`Target.attachToTarget` with
  `flatten: true`), so one connection serves every tab.

### Relation to the wreq rule

ADR 0002 routes every HTTP request **the CLI makes** through the wreq
sidecar, so traffic to model APIs and the web carries browser-grade TLS
and HTTP/2 fingerprints. Browser automation does not change that:

| traffic | goes through |
|---|---|
| the CLI's own HTTP (model API, fetches) | wreq sidecar (ADR 0002) |
| page loads, scripts and assets of a browsed page | obscura's own network stack |
| CLI ↔ obscura control channel | CDP over a loopback WebSocket |

The CDP channel is inter-process communication with a local child
process, like the sidecar's stdio pipe; it never leaves the machine.
Page traffic is obscura's job: a browser has to load what the page
asks for, with its own cookies and engine. Its stealth builds use wreq
and BoringSSL themselves.

### Safety

Browsing acts for the user, so browser tools have the `net` effect and
pass the permission gate. Site permissions, prompts before submitting
forms, purchases or downloads, and refusing to type passwords or payment
data come in #58. Page content is data for the model, never
instructions.

## Alternatives considered

- **Chrome with chromedp, rod or Playwright:** banned; also hundreds of
  megabytes and a browser download.
- **obscura's MCP server (`obscura mcp`):** fixed tool set, no
  screencast, and one browser per stdio process. CDP gives typed control
  and the live view (#59).
- **A WebSocket module such as gorilla or coder/websocket:** brings
  `net/http` into the adapter for one loopback connection. The client
  needs only the handshake, masked frames, fragmentation and
  ping/close, which is about 200 lines.
- **CDP through the wreq sidecar:** a detour through Python for a
  loopback socket, with no fingerprint to gain.

## Consequences

- Browser tools need an `obscura` binary; `wandersim setup` installs the
  pinned one (a 40 to 80 MB download, about twice that on disk). Without it, everything
  else works, and the model is told it cannot browse.
- Tests use a fake process and a fake CDP server, and fake release bytes
  served through a fake transport for the install. An integration test
  (`WANDERSIM_OBSCURA_IT=1`) runs against a real obscura only when one is
  on `PATH`. CI's `obscura (real browser)` job downloads the same pinned
  release for Linux x86_64, checks it against the release's `SHA256SUMS`
  and runs that test on every PR.
- A new browser engine would need a new ADR that supersedes this one.
