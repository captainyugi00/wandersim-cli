# 0008 · Without an API key, fail loudly instead of answering with the mock

- Status: accepted
- Date: 2026-12-04
- Issue: #186
- Supersedes: the `auto` provider mode of [0006](0006-per-call-provider-selection.md)

## Context

ADR 0006 made `api.provider` default to `auto`: with a key the wandersim
API answers, without one the scripted mock does. That kept the UI usable
before sign-in, but it also meant a user who had not set a key, or whose
key vanished (an unset variable, `/logout`, a deleted key file), got
fluent, plausible, fake answers. The only signs were a muted banner and
a status bar item. Silent fake answers are worse than a loud error: a
user can act on an answer they believe is real, and nothing tells them
it is not.

## Decision

- `auto` is removed. `api.provider` is `wandersim` (the default) or
  `mock`. There is no fallback between them in either direction.
- With `wandersim` and no key, `upstream.Switch` fails every call with
  `ports.ErrNoAPIKey` before a request is built, and the shell's router
  asks `upstream.Ready` before every prompt, so a turn fails before
  intent detection, planning, the swarm consent card or any request,
  and nothing is written to the session. The shell shows the error card
  (#164's guidance card): no API key set, run `/login` or set the
  variable named by `api.key_env`, with the sign-up link from
  `auth.links.sign_up`.
- Startup says so loudly: an error-styled banner above the prompt
  (nothing runs until a key is set), an error-styled welcome line, and
  the status bar's provider item reads "no key" in the error style.
  `/model` still lists the embedded catalogue, marked unverified, since
  there is no key to ask `GET /models`.
- The key is still read per call (0006), so `/login` mid-session makes
  the next turn work without a restart.
- The mock is used only when chosen explicitly (`api.provider: "mock"`
  or `WANDERSIM_API__PROVIDER=mock`), for tests, demos and screenshots.
  While it answers, the header and the status bar carry a MOCK marker in
  the error color. The demo commands (`/world demo`, `/workflows demo`)
  never touch a provider and need no key.
- A config that still says `auto` fails to load. The value is listed in
  `internal/config/removed_values.json`; `config.Load` rejects any layer
  (file or environment) that sets it with a `RemovedValueError` naming
  the setting, the value and the replacement: `wandersim` (the default)
  or `mock`. It is never mapped silently to either, since both mappings
  would change what an existing user gets without telling them.
- `wandersim doctor` makes the key a required check with the wandersim
  provider (FAIL, exit 1, with the fix); with the mock it warns that
  answers are scripted.

## Consequences

- A fresh install does nothing useful until the user signs in, and says
  so on every surface instead of pretending.
- Tests that relied on the fallback configure the mock explicitly
  (`mockConfig()` in `internal/app`); the production default is not
  weakened for them.
- Users upgrading with `"provider": "auto"` in their settings get one
  clear load error and a one-word fix.
