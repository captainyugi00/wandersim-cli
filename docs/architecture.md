# Architecture

`// one binary, one middleware, many small agents`

## Rings

See [ADR 0001](adr/0001-layering.md). Dependencies point inward; depguard
enforces it.

```
app ─► tui ─► commands, swarm, brand ─► mw, adapters ─► ports ─► domain
```

## Request path

```
 keypress
   │
   ▼
 tui (Bubble Tea) ──/cmd──► commands registry ──► panel
   │ prompt
   ▼
 swarm.intent ──agentic?──► consent card ──yes──► swarm.planner ─► layers
   │ no                                                    │
   ▼                                                       ▼
 single agent                                    swarm.executor (per layer)
   │                                                       │
   └──────────────────────┬────────────────────────────────┘
                          ▼
        mw: governor ─ fsbroker ─ session ─ meter ─ bus
                          │                         │
                          ▼                         ▼
             ports.Provider ─► ports.Transport   tui (coalesced
                (mock | wandersim)   │            frames at the
                                     ▼            configured FPS)
                          wreq sidecar (python, shared)
```

## Middleware (`internal/mw`)

| part | job |
|---|---|
| governor | bounded workers, weighted semaphores per resource class, memory budget, backpressure |
| fsbroker | jailed, atomic file I/O; deduplicated reads; per-path write ordering; checkpoints for `/rewind` |
| bus | non-blocking fan-out of typed events; slow subscribers drop, publishers never block |
| meter | goroutines, heap, process memory, tokens; read by `/usage` |
| session | stateless sessions: immutable config + append-only transcript on disk |

## Swarm (`internal/swarm`)

A task becomes a **plan**: ordered **layers** of **steps**, each with a
category (explore, design, implement, test, verify, document) and a set of
**verifiers**. Steps in a layer run in parallel as short-lived agents
through the governor. A layer must pass verification before the next one
starts. The world view draws every agent as a pixel-art character.
