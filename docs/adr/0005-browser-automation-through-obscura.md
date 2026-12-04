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

### One shared process, never downloaded

- One `obscura serve` process serves every agent, like the wreq sidecar
  (ADR 0002). It starts lazily on the first browser call, exits after an
  idle timeout, restarts on the next call if it crashed, and is stopped
  when the CLI exits.
- The binary is found at `browser.obscura` in the config, else as
  `obscura` on `PATH`. If neither exists, browser tools fail with install
  guidance (release archive, Scoop, Nix or building from source). The CLI
  never downloads or installs obscura itself.
- It binds `127.0.0.1` only, on a free port from the configured range.
  Each start gets a random `OBSCURA_CDP_TOKEN`, sent as a bearer token,
  so other local processes cannot attach to the agents' pages.
- The binary path, port range and timeouts are config fields
  (ADR 0003).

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

- Browser tools need the `obscura` binary installed by the user. Without
  it, everything else works, and browser tools say how to install it.
- Tests use a fake process and a fake CDP server. An integration test
  (`WANDERSIM_OBSCURA_IT=1`) runs against a real obscura only when one is
  on `PATH`. CI's `obscura (real browser)` job downloads a pinned obscura
  release for Linux x86_64, checks it against the release's `SHA256SUMS`
  and runs that test on every PR. This is CI fetching a test fixture; the
  CLI itself still never downloads obscura.
- A new browser engine would need a new ADR that supersedes this one.
