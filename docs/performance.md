# Performance

`// measured, not assumed`

## Budgets

Targets the middleware must hold. Measured results are below.

| scenario | target |
|---|---|
| idle CLI, no sidecar | < 25 MB RSS, 0% CPU when nothing animates |
| startup to first frame | < 50 ms |
| frame render, 500-message transcript | < 1 ms |
| frame during a long live turn (200 entries, open thinking, 40 tool calls), 200×50 | < 1 ms per tick; deltas coalesce to one redraw a frame |
| live page view, one browser action on the update loop | < 1 ms (decoding the screenshot happens off the loop) |
| swarm world frame, 1 000 agents, 120×40 | < 1 ms (the frame budget at `world.fps` 12 is 83 ms) |
| welcome hero frame, 200×12 | < 1 ms (the frame budget at `ui.fps` 30 is 33 ms) |
| shell frame with a live run's world panel above the prompt, 160×48 | < 1 ms (the frame budget at `ui.fps` 30 is 33 ms) |
| 1 000 queued agents, mock provider | goroutines bounded by config, heap < 64 MB |
| 1 000-agent swarm with a worktree per writing agent | same, and no worktree left behind |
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

### 1 000-agent swarm (`internal/app`, `TestThousandAgentSwarmStaysInBudget`)

The scripted planner slices "fix the bug" into a 4-layer, 1 000-step
plan, and `swarm/executor` runs it on the real middleware. Every step
is a conversation in its own disk-backed session: it streams thinking,
calls `read_file` through the file broker, streams its answer, and is
verified. Layers wait for each other, so the 994-step layer queues on
the pool.

| measure | result | budget |
|---|---|---|
| peak goroutines | 37–60: the 32-worker cap plus a constant base | workers + base + 16 |
| peak live heap | 4.3–4.9 MiB | 64 MiB |
| wall time (8 model slots, 200 µs/token, two model calls per agent) | 13–17 s | n/a |
| leaks after shutdown | none (goleak) | none |

### 1 000-agent swarm with worktrees (`internal/app`, `TestThousandAgentSwarmWithWorktrees`)

The same plan in a git repository: the run gets a worktree, and each of
the 997 implement, test and document steps gets one too, queued under
`worktree.max_active` (32). Every git command holds a CPU slot, and
adding or removing a worktree runs one at a time. The test is skipped on
Windows, where starting a git process takes about 250 ms and the run
would take minutes. Numbers are from the CI budget job (ubuntu-latest).

| measure | result | budget |
|---|---|---|
| peak goroutines | 36: the worker cap plus at most 3 per running git command | workers + base + 16 + 3 × CPU slots |
| peak live heap | 4.6 MiB | 64 MiB |
| wall time | 24 s | n/a |
| worktrees left after the run | none (if_clean) | none |

### Benchmarks

| benchmark | result | issue |
|---|---|---|
| `bus.BenchmarkPublish`: publish to 4 subscribers and receive | 206 ns, 0 allocs | #13 |
| `governor.BenchmarkAcquireRelease`: take and return a slot | 93 ns, 2 allocs | #11 |
| `governor.BenchmarkPoolSubmit`: queue a task on the pool | 309 ns, 1 alloc | #11 |
| `fsbroker.BenchmarkRead`: rationed, jailed 4 KiB read | 79 µs, 20 allocs | #12 |
| `liveness.BenchmarkBeat`: one agent heartbeat | 9 ns, 0 allocs | #78 |
| `liveness.BenchmarkSweep10k`: one stale/reap sweep over 10 000 tracked agents | 175 µs, 0 allocs | #78 |
| `journal.BenchmarkRecord`: keep one event in the recent-events ring | 13 ns, 0 allocs | #77 |
| `roster.BenchmarkStream1000`: record one streamed token for each of 1 000 agents | 96 µs (96 ns per event), 2 allocs (amortized log growth) | #76 |
| `mailbox.BenchmarkThousandsOfAgents`: open 10 000 mailboxes, post one letter to each, take it, free every box | 3.4 ms (335 ns and 224 B per agent), 20 000 allocs; no goroutines | #75 |
| `meter.BenchmarkSnapshot`: read goroutines, heap, usage | 478 ns, 1 alloc | #14 |
| `executor.BenchmarkRun1000`: run a 1 000-step layer of instant agents through the pool, model slots and verification | 2.7 ms (2.7 µs and 2 KB per agent), 24 500 allocs | #43 |
| `mock.BenchmarkStream`: one full greeting reply (thinking, text, usage), unpaced | 3.1 µs, 70 allocs | #16 |
| `resilience.BenchmarkPerToken`: overhead the retry/resume wrapper adds per streamed token | 70–77 ns, 0 allocs (amortized) | #82 |
| `sse.BenchmarkNext`: decode one OpenAI-style delta event | 104–108 ns, 2 allocs | #82 |
| `tui.BenchmarkView500`: one full shell frame with a 500-message transcript, 120×40 | 78 µs, 175 allocs | #19 |
| `tui.BenchmarkFrameLongTurn`: one frame of a long live turn at 200×50 (200 earlier entries, 60 paragraphs of open thinking, 40 tool calls, a markdown answer), View after every message as Bubble Tea runs it. Before → after #200, measured on main after #192 (#205 later added about 0.1 ms of chrome per View) | tick: 1.4 ms → 0.22 ms (3 910 → 475 allocs); one thinking delta and the tick: 3.0–3.4 ms → 0.39 ms; 8 thinking deltas and the tick: 13.7 ms → 1.6 ms; one answer delta and the tick: 2.5 ms → 0.31 ms; 8 answer deltas and the tick: 11.4 ms → 1.3 ms | #200 |
| `tui.BenchmarkFrameLongTurn` again with the working line on the turn's last line all through the turn (#217), with the clock moving one frame per tick. Before → after, same machine | tick: 0.30 ms, 866 allocs → 0.31 ms, 846 allocs; one thinking delta and the tick: 0.57 → 0.56 ms; 8 thinking deltas: 2.38 → 2.45 ms; one answer delta: 0.48 → 0.49 ms; 8 answer deltas: 2.53 → 2.04 ms. The line is new on every state, at no frame cost: a tick redraws the entry only when the glyph, the shimmer, the second or a count moved | #217 |
| `kit.BenchmarkWorkingLine`: render the working line with the full token breakdown, 160 wide | 3.1–3.5 µs, 26 allocs (the count formats; the styles are cut once per kit) | #217 |
| `tui.BenchmarkFrameLongTurn` with tool output (#216): the same turn, every other tool call now a `go test` command with 20 lines of output under it, plus a running command streaming its output a line per chunk. Before → after on one machine, on main after #219 | tick: 0.29–0.34 ms → 0.32–0.35 ms (860 → 867 allocs); one thinking delta and the tick: 0.63 → 0.69 ms; one answer delta and the tick: 0.55 → 0.55 ms; 8 answer deltas: 2.14 → 2.09–2.23 ms; one output line and the tick: 0.63–0.67 ms (1 773 allocs); 8 output lines and the tick: 2.9 ms (8 thinking deltas: 2.4–2.6 ms) | #216 |
| `output.BenchmarkTail`: count a 2 000-line command output (110 KB, colored) and clean its last 5 lines, as a collapsed preview does | 7.3 µs, 12 allocs | #216 |
| `markdown.BenchmarkStreamToken`: append one streamed word to a long markdown answer (headings, lists, a table, a quote, a highlighted code window) and re-render it, width 48 | 22 µs and 108 allocs per token at 5 KB; 31 µs and 110 allocs at 20 KB | #140 |
| `wordmark.BenchmarkFrame`: one hero frame on a 200×12 grid (field, words, glitch) painted into 12 row strings in theme shades | 63 µs, 12 allocs (one per row) | #9, #207 |
| `tui.BenchmarkHeroTick`: one hero tick on the welcome screen, 200×50, and the whole screen drawn | 0.28 ms, 425 allocs | #207 |
| `tui.BenchmarkWorldPanelFrame`: one frame of the shell with a run's world in the panel above the prompt (`ui.world_panel.rows` 10): step the world, draw its rows, then the whole screen, 160×48 | 0.37 ms, 1 089 allocs | #214 |
| `tui.BenchmarkPagePane`: add one browser frame, render the page pane in theme shades and draw the screen, 120×40 | 0.17 ms, 321 allocs | #59 |
| `tui.BenchmarkPrepareShot`: decode a 320×200 PNG screenshot and reduce it, off the update loop | 1.4 ms, 20 allocs | #59 |
| `pixel.BenchmarkReduceScreenshot`: reduce a 1280×800 screenshot to 240×150 luminance pixels | 7.1 ms, 2 allocs | #59 |
| `pixel.BenchmarkEncode`: draw 40 moving sprites on a 160×80-pixel canvas and encode the changed rows | 0.37–0.42 ms, 275 allocs (12×16 sprites) | #45, #141 |
| `world.BenchmarkFrame1000`: one `/world` frame of a 1 000-agent demo mid-run (apply due events, step, draw, encode, dialogue box), 120×40 | 0.20–0.25 ms, 360 allocs (12×16 sprites) | #45, #141 |

Markdown answers stay near flat as they grow because a streamed answer
is split into segments at blank lines and code fences: a segment that
more text follows is final, rendered once and cached per theme and
width, and each token re-renders only the open segment. What still
grows is copying the settled lines into the frame.

The world stays flat as the swarm grows because each room draws at most
its capacity (`world.max_room_agents`, or what fits) and counts the
rest; only drawn agents walk and animate, and unchanged rows are not
re-encoded.

A live turn stays cheap as it grows (#200). Before, every animation
tick and every streamed chunk re-rendered the whole turn: the profile
of `BenchmarkFrameLongTurn` put 54% of the time in `LiveEntry.Lines`,
42% in re-wrapping and re-painting the open thinking (one lipgloss
render per row) and 12% in re-drawing finished tool cards. Bubble Tea
calls View after every message, so at 30 frames a second and a few
hundred tokens a second the update loop spent most of each frame
re-rendering text that had not changed, and the spinner's ticks queued
behind it. Now each block of a turn keeps its rendered lines, keyed by
kit, width, the block's revision and the thinking fold: a tick redraws
only the spinner and running tool cards, and open thinking is wrapped
per hard line, so a delta re-wraps only the line still arriving.
Chunks pulled while the ticks run are held and applied together on the
next tick (or before any other message), so the turn re-renders at most
once a frame however fast the model streams. The tick itself is
scheduled on the wall clock's frame grid (`tea.Every`), so a late frame
does not push every later one back.

Output under tool calls (#216) keeps that shape. Each call's output has
its own cache, keyed by kit, width, the output's revision and its fold,
apart from the call's line: a spinner frame redraws the line, never the
output under it, and twenty finished commands add nothing to a tick. A
running command's output is batched by the shell tool
(`tools.shell_stream`) and coalesced with the other chunks of a frame;
a new chunk re-renders only that call's preview, which cleans just the
lines it shows (`output.Tail` reads from the end and counts the rest
with one byte scan).
