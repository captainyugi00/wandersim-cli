# 0002 · All HTTP through one shared wreq-python sidecar

- Status: accepted
- Date: 2026-12-03
- Issue: #5, implemented in #15

## Context

Every network request, including plain ones, must go through the
[`wreq`](https://pypi.org/project/wreq/) Python library, which gives
browser-grade TLS and HTTP/2 fingerprints. The CLI is a Go binary that
may run thousands of agents, and must use as few resources as possible.

## Decision

- One Python process (`sidecar/wreq_sidecar`) serves the whole CLI. It
  starts lazily on the first request and exits after an idle timeout.
- Go talks to it over the child's stdin/stdout with length-prefixed binary
  frames. Each frame carries a request id, so all agents multiplex over
  one pipe and one `wreq.Client` connection pool.
- Response bodies stream as chunk frames, so model token streams flow
  without buffering whole responses.
- Context cancellation sends a cancel frame. A crashed sidecar fails
  in-flight requests with a typed error and restarts on the next request.
- The Go side implements `ports.Transport`. Nothing else in the codebase
  knows a sidecar exists.

## Alternatives considered

- **One Python process per agent:** about 30 MB each; ruled out.
- **A pure Go HTTP client:** cheaper, but breaks the wreq requirement.
- **Embedding Python (cgo):** complicates cross-compiling and crashes the
  whole CLI if Python fails.

## Consequences

- Fixed cost of about one Python interpreter, paid only while networking.
- Python 3.12+ with `wreq` is a runtime requirement for networked use;
  the UI and mock provider work without it.
- The frame protocol is versioned in its handshake frame.
