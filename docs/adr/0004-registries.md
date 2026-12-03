# 0004 · Registries for every extensible set

- Status: accepted
- Date: 2026-12-03
- Issue: #5

## Context

Commands, themes, verifiers, providers and future agentic modes ("skills")
are open sets. Hardwiring them into switch statements spreads knowledge
across packages and invites duplication.

## Decision

A single generic registry type, `registry.Registry[K comparable, V any]`,
backs every open set:

- Items register by a typed key (`commands.Name`, `theme.Name`,
  `verify.Kind`, ...). Duplicate keys fail at startup.
- Registration happens in `internal/app`, not in `init()`, so wiring stays
  visible in one place and tests can build partial registries.
- Lookups return `(V, bool)`; listing returns entries in a stable,
  declared order.

## Consequences

- Adding a command is a new type plus one registration line.
- No package-level mutable state; parallel tests are safe.
