# 0001 · Inward layering with ports and a composition root

- Status: accepted
- Date: 2026-12-03
- Issue: #5

## Context

The CLI runs many agents that read and write files, call models and render
a live UI. The codebase must stay abstract, typed and free of hardwiring:
no package may reach into another's concrete types, and implementations
must be swappable (mock provider today, wandersim API tomorrow).

## Decision

Dependencies point inward through five rings:

```
             ┌──────────────────────────────────────────┐
  app        │ composition root: picks implementations  │
             ├──────────────────────────────────────────┤
  tui        │ commands · swarm · brand                 │  presentation & orchestration
             ├──────────────────────────────────────────┤
  mw         │ adapters                                 │  middleware & infrastructure
             ├──────────────────────────────────────────┤
  ports      │ interfaces: Provider, Transport, Store…  │
             ├──────────────────────────────────────────┤
  domain     │ typed IDs, messages, events, enums       │  no internal imports
             └──────────────────────────────────────────┘
```

- `internal/domain` holds pure types and imports nothing from the module.
- `internal/ports` declares the interfaces the core needs from the outside
  world and imports only `domain`.
- `internal/mw` (governor, fsbroker, bus, meter, session) is the
  middleware every agent action goes through. It depends on `domain`,
  `ports` and `config`, never on adapters or presentation.
- `internal/adapters/*` implement ports (mock provider, wreq transport,
  disk store). They never import `mw` or presentation packages.
- `internal/brand`, `internal/commands`, `internal/swarm` and `internal/tui`
  consume the layers below through interfaces.
- `internal/app` is the only package that imports concrete adapters and
  wires everything.

`depguard` in `.golangci.yml` encodes these rules; CI fails on violations.

## Consequences

- Swapping the mock provider for the real API is a one-line change in `app`.
- Tests inject fakes through the same interfaces, with no build tags or
  globals.
- Each new package must be added to the depguard rules for its ring.
