# 0006 · Per-call provider selection and an account-wide request gate

- Status: accepted; the `auto` mode is superseded by
  [0008](0008-no-key-fails-loudly.md): without a key, calls now fail
  loudly and the mock answers only when chosen explicitly. Per-call key
  reads and the request gate stand.
- Date: 2026-12-04
- Issue: #155, part of #153

## Context

The CLI now talks to the real wandersim API, but it must keep working
without a key: the mock provider drives the whole UI for anyone who has
not signed in. A user may also sign in (`/login`, #156) or out in the
middle of a session, and expects the next answer to use the new state
without a restart.

The API allows 8 concurrent requests per account. The swarm can run
thousands of agents, and several sessions may share one process. Each
agent turn already holds a governor `model` slot, but that slot spans
tool calls too and does not cover every path to the API.

## Decision

- `api.provider` is `auto` (default), `wandersim` or `mock`.
  `mw/upstream.Switch` decides **per call**: in `auto` it asks the
  `ports.KeySource` before every `Stream` and `Models`; with a key the
  API answers, with `ports.ErrNoAPIKey` the mock does, and any other
  key-source error surfaces. No provider is chosen at startup.
- Each side has its own `mw/resilience` wrapper, so retries and
  resumption work the same on both.
- One `mw/upstream.Gate` (`api.max_concurrent`, default 8) bounds API
  requests in flight across the process. It is applied through
  `resilience.Deps.Gate`, per try: the slot is taken before the
  first-byte watchdog starts and released when the try ends, so queueing
  never counts as a stall and no slot is held while backing off. A
  waiting agent holds its liveness lease. The mock is not gated.
- The key comes from `adapters/keystore` (#156): the environment
  variable named by `api.key_env` first, then the key file `/login`
  saves. The config's environment layer skips that variable, so the key
  never becomes configuration.

## Consequences

- Signing in or out takes effect on the next model call.
- The key source is read once per call; implementations must be cheap
  (an environment lookup, a cached file read).
- No more than `api.max_concurrent` API requests leave the process,
  however many agents run; the rest wait their turn without being reaped.
