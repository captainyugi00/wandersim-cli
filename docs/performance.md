# Performance

`// measured, not assumed`

## Budgets

Targets the middleware must hold. Measured results are below.

| scenario | target |
|---|---|
| idle CLI, no sidecar | < 25 MB RSS, 0% CPU when nothing animates |
| startup to first frame | < 50 ms |
| frame render, 500-message transcript | < 1 ms |
| 1 000 queued agents, mock provider | goroutines bounded by config, heap < 64 MB |
| concurrent reads of one file | one disk read (single-flight) |
| sidecar (when networking) | one process total, exits when idle |

## Measured

Numbers from `make bench` and the stress test on a 16-thread Windows 11
laptop (Go 1.27). CI reruns everything on every push and publishes the
results in the run summary.

### 1 000 agents (`internal/app`, `TestThousandAgentsStayInBudget`)

1 000 agents each take a model slot, stream a full answer from the mock
provider through `mw/resilience`, and append to one disk-backed session.
The governor queues them, so concurrency stays at the configured caps.

| measure | result | budget |
|---|---|---|
| peak goroutines | 57–58: the 32-worker cap plus a constant base | workers + base + 16 |
| peak live heap | 2.8–3.0 MiB | 64 MiB |
| wall time (8 model slots, 200 µs/token) | 4.8 s | n/a |
| leaks after shutdown | none (goleak) | none |

The CI job fails if either ceiling is crossed, and every package with
tests runs `goleak.VerifyTestMain`. `internal/archtest` enforces that.

### Benchmarks

| benchmark | result | issue |
|---|---|---|
| `bus.BenchmarkPublish`: publish to 4 subscribers and receive | 206 ns, 0 allocs | #13 |
| `governor.BenchmarkAcquireRelease`: take and return a slot | 93 ns, 2 allocs | #11 |
| `governor.BenchmarkPoolSubmit`: queue a task on the pool | 309 ns, 1 alloc | #11 |
| `fsbroker.BenchmarkRead`: rationed, jailed 4 KiB read | 79 µs, 20 allocs | #12 |
| `liveness.BenchmarkBeat`: one agent heartbeat | 9 ns, 0 allocs | #78 |
| `liveness.BenchmarkSweep10k`: one stale/reap sweep over 10 000 tracked agents | 175 µs, 0 allocs | #78 |
| `meter.BenchmarkSnapshot`: read goroutines, heap, usage | 478 ns, 1 alloc | #14 |
| `mock.BenchmarkStream`: one full greeting reply (thinking, text, usage), unpaced | 3.1 µs, 70 allocs | #16 |
| `resilience.BenchmarkPerToken`: overhead the retry/resume wrapper adds per streamed token | 70–77 ns, 0 allocs (amortized) | #82 |
| `sse.BenchmarkNext`: decode one OpenAI-style delta event | 104–108 ns, 2 allocs | #82 |
| `tui.BenchmarkView500`: one full shell frame with a 500-message transcript, 120×40 | 78 µs, 175 allocs | #19 |
| `wordmark.BenchmarkFrame`: render one splash frame | 0.27 ms | #9 |
