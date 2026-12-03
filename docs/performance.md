# Performance

`// measured, not assumed`

## Budgets

Targets the middleware must hold. CI benchmarks publish numbers to every
run's summary; this table gets real numbers as each issue lands (#17).

| scenario | target |
|---|---|
| idle CLI, no sidecar | < 25 MB RSS, 0% CPU when nothing animates |
| startup to first frame | < 50 ms |
| frame render, 500-message transcript | < 1 ms |
| 1 000 queued agents, mock provider | goroutines bounded by config, heap < 64 MB |
| concurrent reads of one file | one disk read (single-flight) |
| sidecar (when networking) | one process total, exits when idle |

## Measured

| benchmark | result | issue |
|---|---|---|
| `mock.BenchmarkStream`: one full greeting reply (thinking, text, usage), unpaced | 3.0 µs, 70 allocs | #16 |
| `resilience.BenchmarkPerToken`: overhead the retry/resume wrapper adds per streamed token | 70 ns, 0 allocs (amortized) | #82 |
| `sse.BenchmarkNext`: decode one OpenAI-style delta event | 104 ns, 2 allocs | #82 |
| _rest pending_ | | #17 |
