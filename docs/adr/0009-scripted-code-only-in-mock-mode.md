# 0009 · Scripted code runs only in mock mode, chosen at the composition root

- Status: accepted; the intent lexicon it lists as shared data is removed by
  [0010](0010-the-model-starts-swarms.md)
- Date: 2026-12-04
- Issue: #189

## Context

The mock provider drove the whole UI before the wandersim API existed,
and other pieces grew scripted stand-ins next to it: the swarm planner
filled templates from `fixtures/plans.json` whatever the provider, so a
signed-in user's swarms were sliced by canned plans, not by the model.
Nothing in the code tied these stand-ins to the mock, so a new one could
leak into real runs the same way, silently.

ADR 0008 made the provider an explicit choice (`api.provider` is
`wandersim` or `mock`, never a fallback). This record makes every other
mode-dependent component follow that choice structurally.

## Decision

- Everything that differs by provider mode is a field of one `backend`
  value in `internal/app`: the model provider the stack calls and the
  swarm planner. Each mode registers exactly one backend in a registry
  keyed by the mode (`registry.Registry`, filled in `newBackends`, never
  in `init()`).
- At startup the registry must hold a backend for every
  `domain.ProviderMode` and every backend must fill every field;
  otherwise the CLI refuses to start (`errNoBackend`). A new mode, or a
  new mode-dependent component, without a real implementation is
  therefore a startup error caught by the tests, never a silent
  fallback to a scripted one.
- The stack is built from the configured mode's backend only. In
  `wandersim` mode the mock adapter is never constructed: its scenes,
  notes and token pacing cannot answer, and the planner is `plan.Model`.
  In `mock` mode the mock provider answers and `plan.Scripted` plans.
- Scripted data that is legitimate in both modes stays shared: the model
  catalogue (`models.json`: prices, context windows, tags; the API's
  `GET /models` decides which models are listed), the intent lexicon
  (`intent.json`, a heuristic, not an answer) and the verifiers (shell
  commands and file checks; no verdict is scripted).
- Explicit demos (`/world demo`, `/workflows demo`) play made-up swarms
  on their own feed and roster in either mode. They never reach the bus,
  the roster or the meter, and their worlds are marked `DEMO`.

## Consequences

- With a key and the wandersim provider, no text, plan, tool call,
  verdict or summary comes from a fixture. `internal/app`'s gating test
  builds the wiring in `wandersim` mode over a fake transport and checks
  that the model answers, the planner is the model planner and the mock
  was never built.
- Adding a mode-dependent component means adding a `backend` field and
  an implementation for every mode; the startup check fails until both
  exist.
- Planning costs one or more model calls per swarm, metered and gated
  like any other call.
