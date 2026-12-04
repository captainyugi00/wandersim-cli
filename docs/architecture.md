# Architecture

`// one binary, one middleware, many small agents`

## Rings

See [ADR 0001](adr/0001-layering.md). Dependencies point inward; depguard
enforces it.

```
app ─► tui ─► commands, swarm, update, brand ─► mw, adapters ─► ports ─► domain
```

## Request path

```
 keypress
   │
   ▼
 tui (Bubble Tea) ──/cmd──► commands registry ──► panel
   │ prompt
   ▼
 main agent ──swarm / agent tool──► consent card ──yes──► swarm.planner ─► layers
   │ (the model decides)                                            │
   │                                                                ▼
   │ ◄──────────── report (tool result, or a letter) ─── swarm.executor (per layer)
   │                                                                │
   └──────────────────────┬─────────────────────────────────────────┘
                          ▼
        mw: governor ─ fsbroker ─ session ─ meter ─ bus
                          │                         │
                          ▼                         ▼
  upstream.Switch ─key?─► resilience ► gate ► wandersim ─► ports.Transport
        │ no key: ErrNoAPIKey, nothing sent                    │
        │ api.provider mock (explicit only)                    ▼
        ▼                                        wreq sidecar (python, shared)
  resilience ► mock

  tui ◄── coalesced frames at the configured FPS
```

## Middleware (`internal/mw`)

| part | job |
|---|---|
| governor | bounded workers, weighted semaphores per resource class, memory budget, backpressure |
| fsbroker | jailed, atomic file I/O; deduplicated reads; per-path write ordering; checkpoints for `/rewind` |
| checkpoint | per-session logs of files' previous content, read by `/rewind` |
| bus | non-blocking fan-out of typed events; slow subscribers drop, publishers never block |
| meter | goroutines, heap, process memory, tokens; read by `/usage` |
| session | stateless sessions: immutable config + append-only transcript on disk |
| resilience | wraps the provider: retries with backoff and full jitter, honours `Retry-After`, cuts off stalled tries, resumes broken answers without repeated or missing text |
| liveness | heartbeats per agent; marks silent agents stale, then reaps them: context cancelled, release hooks run |
| journal | bounded ring of recent events, read by `read_events` |
| mailbox | one bounded mailbox per running agent; peers and the user post letters, the agent's conversation takes them at turn boundaries |
| procs | every command the agents start: agent, masked command line, cwd, state, exit code, output tail, long-running and stale flags; bounded, stops only its own commands; read by the thread list and `/kill` |
| roster | every agent's live state from the bus (status, liveness, layer, note) and a capped log of its text, thinking, tool calls and messages, read by `/agents` |
| worktree | one git worktree per agent on its own branch; tracks owner, branch, base and status; merge-back hooks; cleanup policy; finds orphans |
| upstream | picks the provider per call (`Switch`) and bounds API requests in flight across the process (`Gate`) |

## Provider (`adapters/wandersim`, `mw/upstream`)

The wandersim API speaks the OpenAI Chat Completions format at
`api.base_url` (default `https://wandersim.lol/v1`). The adapter
implements `ports.Provider` over `ports.Transport`, so every request
goes through the shared wreq sidecar.

| call | request | result |
|---|---|---|
| `Stream` | `POST /chat/completions`, `stream: true`, `stream_options.include_usage`, `max_tokens` from `api.max_tokens` | SSE chunks decoded as they arrive |
| `Models` | `GET /models` | the ids the key can call, merged with the embedded catalogue |

**Request mapping.** The system prompt becomes a `system` message;
assistant tool calls carry their arguments as a JSON string; tool
results are `role: "tool"` messages with `tool_call_id`; tools are
`{type: "function", function: {name, description, parameters}}`.
Thinking is never sent back. When the request ends with an assistant
message (a broken answer that `mw/resilience` resumes), that partial
answer is sent as the last message so the model continues it; what it
repeats is trimmed by the resilience overlap guard. Reasoning effort is
mapped by `api.effort` (`field` and per-effort JSON `values`); the API
documents no effort field yet, so the default sends nothing.

**Stream decoding.** `content` becomes `TextDelta`, `reasoning_content`
becomes `ThinkingDelta` (for every model), tool-call fragments are
assembled per `index` and emitted as whole `ToolCallChunk`s when the
choice finishes, the usage chunk becomes one `UsageChunk`, and `[DONE]`
ends the stream with a `DoneChunk` (`stop` → end, `length` → max_tokens,
`tool_calls` → tool_use, `content_filter` → filtered). `completion_tokens`
includes the reasoning tokens, so `OutputTokens` is
`completion_tokens - reasoning_tokens` and `ThinkingTokens` the
reasoning tokens: priced once each. A stream without usage is estimated.
A stream that ends before `[DONE]` fails with a retryable
`ErrTruncated`. Breaking out of the iterator cancels the request and
closes the body.

**Errors.** `{"error":{"message","type","code"}}` becomes
`*domain.APIError` with the status, the typed code, the raw code and
the message; the 400 codes are `invalid_request`, an unknown code is
`unknown` with the raw code kept, and an error without a code (the
model's own) is `model_error`. A documented status without that body
still maps to its code; other statuses become `*ports.StatusError`.
`Retry-After` is honoured. Only 429, 502 and 503 retry (`mw/resilience`).

**Models.** The catalogue is `assets/data/models.json`
(`wandersim.LoadCatalogue`): real prices and context windows, shared by
both modes. Catalogue models the API lists keep their catalogue order,
pricing, context, tags and `vision`; ids the catalogue lacks follow,
unpriced, with `api.default_context`; catalogue ids the key cannot call
are dropped.

**Choosing the provider** ([ADR 0006](adr/0006-per-call-provider-selection.md),
[ADR 0008](adr/0008-no-key-fails-loudly.md)). `api.provider` is
`wandersim` (default) or `mock`; there is no fallback between them.
Everything that depends on the mode, the provider and the swarm planner,
comes from that mode's backend, registered in `internal/app/backends.go`
([ADR 0009](adr/0009-scripted-code-only-in-mock-mode.md)); startup fails
if a mode lacks one, and in `wandersim` mode the mock is never built. An
archtest keeps the mock adapter and the template planner out of every
other production file. With `wandersim`, the provider
(`upstream.Only`) asks the `ports.KeySource` on every call,
and `Models` too: without a key the call fails with `ports.ErrNoAPIKey`
before any request is built. The shell's router asks `upstream.Ready`
before every prompt, so a keyless turn fails before any model call,
planning or consent card, and the shell shows the no-key error card.
A key saved mid-session takes effect on the next call. The mock answers
only when `api.provider` is `mock`, and the header and status bar then
show a MOCK marker. A config still set to the removed `auto` fails to
load (`internal/config/removed_values.json`). The key source is
`adapters/keystore`: the variable named by `api.key_env`
(`WANDERSIM_API_KEY`) first, else the key file `/login` saved
(`auth.key_file`, user-only). The config's environment layer skips that
variable, so the key never enters the config.

**Account-wide limit.** The API allows 8 concurrent requests per
account. One `upstream.Gate` of `api.max_concurrent` slots serves every
agent and session in the process. `mw/resilience` takes a slot before
each try and before its first-byte watchdog starts, holds it until the
stream ends or the consumer stops, and gives it back while backing off.
A waiting agent holds its liveness lease, so a queue of agents is never
counted as stalled or reaped, and no reconnect storm follows.

The gate's limit adapts (AIMD, `api.adaptive`). Each slot's release
hears how its try ended. A 429, 502 or 503 multiplies the limit by
`shrink` (0.5), at most once per `shrink_every` so one burst of
failures in flight together shrinks it once, never below `min`;
`grow_after` successes in a row add one, up to `api.max_concurrent`.
Requests in flight are never cut: a shrunk limit only holds new ones
back, and waiters queue first come, first served, so a limit change
cannot strand one. `/status` shows the live limit above the settings.

## Liveness

Nothing hung may linger. `mw/liveness.Tracker` (one per stack) tracks
every agent that registers:

```go
ctx, lease, err := tracker.Register(ctx, sessionID, agentID)
defer lease.Done()                 // normal end: ctx cancelled with ErrDone
lease.OnRelease(func(cause error) { /* free mailbox, handle worktree */ })
lease.Beat()                       // explicit heartbeat (one atomic store)
release := lease.Hold()            // waiting on purpose (a permission card)
                                   // or liveness.Hold(ctx) from code under ctx
defer release()
```

The agent runs under the returned `ctx`. Any event it publishes on the
bus (`Meta.Session` + `Meta.Agent`) is a heartbeat too, because the
tracker follows the bus; a terminal `AgentStatusChanged` ends the lease.
An agent silent for `liveness.stale_after` is marked stale; a beat makes
it live again. Silent for `liveness.reap_after` more, it is reaped: its
context is cancelled with `liveness.ErrReaped`, its `OnRelease` hooks
run with that cause (the worktree manager applies its cleanup policy,
the mailbox is freed), and it is no longer tracked. Each step publishes
`AgentLivenessChanged{Liveness: stale | live | reaped, Silent}`, which
agent views render. `Tracker.Agents()` lists every tracked agent's
state. One sweeper goroutine checks silences every `liveness.sweep`, and
only while something is tracked.

## Mailboxes

Any running agent can be written to: by another agent (`send_message`)
or by the user, who joins its conversation. `mw/mailbox.Mailboxes`
(one per stack) holds one box per agent:

```go
box, err := mail.Open(agent)       // when the agent spawns; ErrOpen if it has one
defer box.Close()                  // with the agent: frees the box, drops what is left
err = mail.Post(from, to, text)    // domain.You for the user; ErrNoMailbox, ErrFull,
                                   // ErrTooLong, ErrEmpty
letters := box.Take()              // empties the box, oldest first
```

A box holds at most `mailbox.capacity` letters of at most
`mailbox.max_letter` each; a full box refuses new letters (the sender
hears `ErrFull`) instead of growing or dropping old ones. Boxes start no
goroutines and allocate nothing until a letter arrives.

A `chat.Conversation` with an `Inbox` takes its letters at turn
boundaries: before every model call, and after an answer. Each letter
becomes a user message in the agent's transcript, framed by the
`mail_user` or `mail_peer` prompt (`assets/data/prompts.json`), and is
published as `MailDelivered{Meta.Agent: recipient, From, Text}`. A
letter that arrives while the model answers continues the turn, so the
agent replies to it before its turn ends. Step agents open their box
when they spawn and close it when they end (also when reaped); the main
agent has one for the shell's lifetime, read at its next turn.

### Watching and joining (`mw/roster`, `/agents`)

`mw/roster.Roster` (one per stack) follows the bus from the start and
keeps, for every agent that publishes, a `Summary` (status, liveness,
layer and category from `PlanReady` and `LayerChanged`, latest note,
progress) and a log of `Entry` values: text and thinking (consecutive
deltas joined), tool calls with a `roster.preview_runes` preview of
their arguments, results, status changes, messages it sent and letters
it received. Each log is capped at `roster.history` bytes, oldest text
first. At most `roster.max_agents` agents are kept, and finished or
reaped ones are forgotten first. `List()` and `Get(id)` copy under a
lock, and `Changed()` wakes one waiting view. The roster costs one
goroutine, its bus subscription.

`/agents` reads only the roster, so switching agents is instant. It
writes through the mailboxes as `domain.You`. The panel is a still view
that wakes on `Changed()`: it costs nothing while no agent acts. The
world hands over to it: `enter` on a selected agent in the live `/world`
opens `/agents <agent>`.

The roster also groups agents by swarm run. An event's `Meta.Run`
puts its agent in that run (the agent's own stream, which carries no
run, follows the agent), and `RunChanged` gives the run its label,
task, status and closing note. Every `Summary` carries its run, plan
step, current activity (its latest tool call, or the tail of what it
is saying, cut to `roster.preview_runes` on one line), tokens and cost
(from `UsageRecorded`), and when it started and ended.

| call | does |
|---|---|
| `Runs()` | every run, oldest first, with agent counts (active, done, failed, stale), tokens and cost: one pass over the runs' agents |
| `GetRun(id)` | one run, the same way |
| `RunAgents(id, offset, limit)` | one window of a run's agents in the order they joined, and how many it has: a view of thousands copies only the rows it shows |

At most `roster.max_runs` runs are kept; past that the oldest ended run
is forgotten with its agents (the oldest run when none has ended).

## Worktrees

`mw/worktree.Manager` gives each coding agent an isolated checkout, so
agents never write over each other or over the user's files. The shell
owns one manager for the repository around the workspace.

| call | does |
|---|---|
| `Create(ctx, agent, base)` | `git worktree add` on branch `<prefix>/<session>/<agent>` at `base` (HEAD when empty), under `worktree.dir` |
| `CreateQueued(ctx, agent, base)` | `Create`, but at `worktree.max_active` it waits for a worktree to be removed instead of failing with `ErrLimit` |
| `Commit(ctx, id, message)` | commits everything in the checkout, when anything changed |
| `Merge(ctx, into, from, message)` | merges `from`'s branch into `into`'s checkout; a conflict aborts the merge and returns `ErrConflict` naming the paths |
| `Pending(ctx, branch)`, `Dirty(ctx)` | what merging one of the manager's branches into the user's checkout would bring (its commits and files), and the checkout's uncommitted changes |
| `Apply(ctx, branch, message)` | merges one of the manager's branches into the user's current branch; refuses a dirty tree (`ErrDirty`) and nothing new (`ErrNothing`); a conflict aborts (`ErrConflict`); never forces |
| `Discard(ctx, branch)` | removes a merged branch and the worktree that has it checked out, tracked or orphaned; nothing unmerged is lost |
| `List()`, `Get(id)` | tracked worktrees: owner, branch, base commit, path, status |
| `Finish(ctx, id)` | marks the agent done, runs the `OnFinish` hooks (merge-back), then applies `worktree.cleanup` |
| `Remove(ctx, id, force)` | removes the checkout; the branch is deleted only if nothing on it is unmerged |
| `Orphans(ctx)`, `Reap(ctx, wt)` | worktrees on the prefix that this run does not track (a crashed session's), and their removal once the user agrees |
| `Close(ctx)` | applies the cleanup policy to every worktree; runs when the shell exits |

The swarm executor's contract: call `Create` before an agent's first
write, root that agent's file broker and shell tool at `Worktree.Path`,
and call `Finish` when the agent ends (see "Worktrees in a run" under
the executor). Every change publishes
`WorktreeChanged` (owner in `Meta.Agent`; status `active`, `finished`,
`removed`, `orphaned` or `failed`).

The cleanup policy is `if_clean` (remove worktrees with no changes and
no commits beyond their base or the branch `Merge` merged them into),
`always` or `never`. A merged worktree's branch is deleted with it. Every git command
holds a CPU slot, counts as an open handle and is cut off after
`worktree.git_timeout`; at most `worktree.max_active` worktrees exist at
once. Commands that add, list or remove worktrees run one at a time,
because git does not guard `.git/worktrees` against concurrent changes. The manager refuses to remove the user's own worktree, a path
outside its directory, or a branch outside its prefix, and refuses a
worktree directory inside the repository.

### Live diffs

`mw/worktree.Tracker` keeps each worktree's diff against its base
current, as well as the user's workspace diff against `HEAD` (id
`workspace`, for agents without a worktree). It listens on the bus.
`FileWritten` and `FileRemoved` mark the writer's worktree dirty, found
through `Meta.Agent`. `WorktreeChanged` adds or drops a worktree. Once
writes pause for `worktree.diff_debounce`, it recomputes only that
worktree with `git diff --raw --numstat -M` plus the untracked files,
and publishes `DiffUpdated`. The timer is armed only while something is
dirty, so the tracker does no work when nothing writes. If the bus drops
events for it, every target is refreshed.

| call | does |
|---|---|
| `Targets()` | every tracked checkout with its latest `domain.DiffStat` (files, change kind, renames, +/- counts); no git, safe per frame |
| `Refresh(ctx, id)` | recompute one target now |
| `Diff(ctx, id, path)` | one file's `domain.FileDiff`: hunks with old and new line numbers |

Binary files, and files or diffs over `worktree.diff_max_size`, are
flagged in the stats and returned without hunks. Shell commands change
files without `FileWritten`, so their edits show up at the next write
or `Refresh`.

## Streaming

Tokens are never batched on the way to the screen. The sidecar forwards
each upstream read as one frame (docs/adr/0002), `adapters/sse` returns
each event as soon as its blank line arrives, and `mw/resilience`
forwards each delta the moment it gets it.

When the upstream fails, the failure stays quiet. Retryable errors
(network, timeouts, 408, 429, 5xx, stalls) are retried with exponential
backoff and full jitter (`retry.base_delay` doubling up to
`retry.max_delay`), never sooner than a `Retry-After` asks. The budget
is time, not a count: `retry.max_elapsed` (3m) is the longest outage a
call rides out, and the last wait is cut so the last try lands on it;
`retry.attempts` caps tries too when it is not 0. Between tries the
stream carries a `Reconnecting` chunk, which the UI shows as a dim
"upstream unavailable, retrying in 12s (attempt 4)" for a 429, 502 or
503, and "connection lost" for a transport failure. If
answer text had already arrived, the next try asks the model to continue
that text. Any repeat of its tail is trimmed before display, and a
`Resumed` chunk marks the seam. Only a spent budget, or an error that
retrying cannot fix (bad request, auth, credits), reaches the user as an
error.

## Permissions

Every tool call passes the session's `swarm/permission.Gate` before it
runs. Each tool declares an effect: `read`, `write`, `exec` or `net`.
The gate decides in this order:

1. A `permissions.deny` rule names the tool: denied.
2. A `permissions.allow` rule names the tool: allowed.
3. The tool's effect is not in `permissions.ask`: allowed. By default
   only reads run without asking.
4. The user answered "always" earlier in the session: allowed.
5. Otherwise the user is asked.

The question reaches the shell through `tui.Prompts`. It appears as a
card inline in the turn. To answer, use the arrow keys and `enter`, the
digits `1`–`3`, or a click; `esc` denies. The stream waits while the
card is open. If the turn ends first, the call is refused. A denied call
returns an error result to the model and does not run. Grants last for
the session only. Rules live in one `permission.RuleSet` that every
session's gate reads, so `/permissions` changes apply at once. Every decision is kept, with its source (rule, grant
or user), and published as a `PermissionDecided` event.

## Tools

`swarm/tools` is the agents' toolset:

| tool | effect | does |
|---|---|---|
| `read_file` | read | numbered lines, with an offset and limit |
| `list_dir` | read | lists a directory |
| `glob` | read | finds paths; `**` crosses directories |
| `grep` | read | RE2 search, skipping binary and very large files |
| `write_file` | write | creates or replaces a file |
| `edit_file` | write | replaces one exact match |
| `shell` | exec | runs a command, with a timeout and capped output, holding a CPU slot |
| `swarm` | read | plans a task and runs it as a swarm; returns the run's report (see [Spawn tools](#spawn-tools-and-consent-swarmrouter-swarmconsent)) |
| `agent` | read | runs one sub-agent of a category, with no planning; returns its report |

Descriptions, JSON schemas and effects live in
`internal/assets/data/tools.json`. `tools.NewSet` refuses an
implementation without an entry, or an entry without an
implementation. File tools go through `mw/fsbroker`: they cannot leave
the workspace, reads are rationed, and writes are atomic and published
as `FileWritten`. Their limits come from the `tools` config section, as
does the shell command line for each OS. The shell's family (Windows
PowerShell 5.1, PowerShell 7, cmd.exe or POSIX sh) is looked up by
program name in `assets/data/shells.json`; the `shell` tool's
description names the command line and the family, so a model that
skims the system prompt still sees which syntax to write. Every tool
call publishes `ToolStarted` and `ToolFinished` (with how long it
took).

## System prompt

Every request's system prompt is assembled by `chat.Conversation` in a
fixed order, what changes least first, so a cached prefix survives most
turns:

1. **Built-in prompt** (`assets/data/system.md`, loaded with
   `prompts.json` by `chat.LoadPrompts`): who the agent is, how it
   works, and that delegation follows the runtime manual. Always sent.
2. **User prompt**: the one `/prompts` assigns to the model, or the
   default (`swarm/sysprompt`). It adds to the built-in prompt; it never
   replaces it. A model without one runs the built-in prompt alone,
   and nothing warns about it.
3. **Runtime manual** (below), rendered once per agent at startup.
4. **Environment** (`assets/data/environment.md`, rendered by
   `manual.Env`): OS and arch, the shell tool's command line with its
   family and a one-line syntax reminder from `shells.json`, the
   directory the agent works in, git (repository or not, branch, clean
   or uncommitted changes), today's date and the model id.
   `app.environment` gathers the facts; a conversation reads them once
   at the start of each turn (`Conversation.Env`), so they stay current
   and do not change mid-turn. Nothing runs git for it: the branch and
   status come from the diff tracker's cached workspace target, and the
   only git call is the cached `Repo` check before the tracker's first
   read. Clean-or-dirty, rather than a file count, keeps the block
   stable between edits.
5. **Goal**, when the session has one.

Step agents in a swarm get the same order: the built-in prompt, the
user's, their own manual and the environment of their worktree (or the
workspace when they share it); their brief arrives as the first user
message.

## Self-awareness

Agents know the CLI they run in. Two parts:

**Runtime manual.** `swarm/manual` renders `assets/data/manual.md`, a
`text/template`, into every agent's system prompt. The prose lives in
the template; every list and number comes from its input: the toolset's
specs, the command registry's specs and the config (slots, budgets,
liveness timeouts, tool limits, permission effects). Nothing in it is
maintained by hand; adding a tool or command adds it to the manual.
`app.runtimeManual` builds it; swarm agents get theirs the same way.

**Self-awareness tools** (`swarm/tools/self.go`, all `read`). Each call
holds a CPU slot from the governor; the report tools publish the event
the UI renders.

| tool | does |
|---|---|
| `report_status` | publishes `AgentStatusChanged` (terminal statuses are the runtime's to set) |
| `report_progress` | publishes `AgentProgressed{Done, Total, Note}` |
| `send_message` | posts into the recipient's mailbox (fails if it has ended or its box is full), then publishes `AgentSaid{To, Text}` |
| `list_agents` | liveness of every tracked agent, marking the caller |
| `read_events` | recent events of the caller's session from `mw/journal`, with a cursor |
| `runtime_status` | governor slots in use and waiting, pool, memory, goroutines, heap, handles, tokens, cost |

`mw/journal` is a fixed ring (`introspection.event_history`) fed from
the bus, without the token stream. `read_events` returns at most
`introspection.max_events` per call and summarises events larger than
`introspection.max_event_size`.

## Browser (obscura)

Agents browse through [obscura](https://github.com/h4ckf0r0day/obscura)
only (ADR 0005). `adapters/obscura` runs one shared `obscura serve`
process for every agent:

- The binary comes from `browser.obscura`, else `obscura` on `PATH`,
  else the pinned release `wandersim setup` installed under
  `browser.install_dir` (`obscura-<version>-<variant>/`). Nothing is
  downloaded at call time.
- `obscura.Installer` installs that release (ADR 0005, amended): the
  build for this GOOS/GOARCH and `browser.variant` comes from
  `assets/data/obscura.json` (version, asset names, SHA-256 from the
  release's `SHA256SUMS`); the archive comes through the wreq sidecar
  (`github.Releases.Open`), is checked against the pinned hash before
  it is unpacked, and only the listed files are unpacked, refusing
  any entry that could escape. A build directory is renamed into place
  once complete, so re-runs are idempotent. `wandersim setup` runs it in
  the foreground; the shell runs it in the background after the sidecar
  step (`tui.BrowserSetupMsg` on the status bar). `browser.provision:
  false` turns it off.
- `app.browserState` decides at session start, from the file system,
  whether obscura is there, and again when the background install
  finishes. While it is not, `tools.HideWhile(…, tools.Browsing, …)`
  removes the `browser_*` tools from every agent, the runtime manual
  drops its browsing section for a line on `wandersim setup`, and the
  environment block says `Browser: not installed`.
- It starts on the first browser call, on the first free loopback port
  in `browser.ports`, with a fresh `OBSCURA_CDP_TOKEN`. The call waits
  until the CDP port accepts connections (`browser.start_timeout`).
- After `browser.idle_timeout` without a call it is stopped. If it
  crashes, the next call starts a new one. The stack kills it when the
  CLI exits. On Linux, the kernel also kills it if the CLI dies.
- The process counts as one handle in `/usage`.

`adapters/cdp` implements `ports.Browser` on top of it. It speaks CDP
over one loopback WebSocket, using a small RFC 6455 client written for
this purpose, with no `net/http` and no third-party module. It refuses
any address that is not loopback and sends the start's bearer token.

- Calls and answers match by id. Events go to the tab they belong to.
- Each tab is a flattened session (`Target.attachToTarget` with
  `flatten: true`) with `Page`, `Runtime` and `Network` enabled. Every
  tab keeps its last `browser.console_buffer` console messages and
  `browser.network_buffer` requests in rings.
- A message larger than `browser.max_message` closes the connection.
- When obscura restarts (a new endpoint generation) or the socket
  drops, the next call reconnects. The old tabs are gone, and calls on
  them fail with `ports.ErrNoTab`.
- Tests run against a fake CDP server. `WANDERSIM_OBSCURA_IT=1` also
  runs one test against a real obscura on `PATH`; CI's `obscura (real
  browser)` job does that on every PR with a pinned, checksum-verified
  Linux release. obscura writes every number as a float (`42.0`), so
  `Evaluate` rewrites integral ones (`42`) to keep results decodable into
  Go integers.

Agents use it through twelve `browser_*` tools in `swarm/tools`, all
with the `net` effect, so each call passes the permission gate and
holds a governor net slot:

| tool | does |
|---|---|
| `browser_tabs` | lists, opens, closes or switches tabs |
| `browser_navigate` | loads a URL and waits for the document |
| `browser_read_page` | an outline of the page, each element with a `[ref]` |
| `browser_find` | elements by text, label or CSS selector |
| `browser_click`, `browser_type`, `browser_key`, `browser_scroll` | input, by ref or point |
| `browser_screenshot` | captures the visible page |
| `browser_eval` | a JavaScript expression's JSON value |
| `browser_console`, `browser_network` | the tab's recent console messages and requests |

Every agent has its own current tab. The page-side scripts live in
`assets/data/browser/`, and they tag elements with a ref attribute
instead of returning DOM handles. Results are capped at
`browser.max_result`. The read and find limits, the call timeout and
the scroll step come from the `browser` config section.

### Live page view

The shell shows what the browsing agents see, in a pane to the right
of the transcript. It opens with the first browser action once the
terminal is at least `ui.page.min_width` wide, and it takes
`ui.page.ratio` of the width.

- Every browser tool publishes a frame to a `tui.PageFeed`. A frame
  holds the agent, tab, URL, title and action. After an acting tool
  (open, navigate, click, type, key, scroll, screenshot), the frame
  also carries a screenshot when `browser.live_view` is on. Publishing
  never blocks: past `ui.page.pending` unread frames, the oldest are
  dropped.
- The shell's listen command decodes the PNG off the update loop and
  reduces it to `ui.page.shot_width` luminance pixels.
- On the loop, the pane fits the image to its size and draws it with
  the brand's half-block pixel renderer (`brand/pixel`). It uses
  `ui.page.shades` shades from the theme's darker base color to its
  lighter one, so a page reads in the theme's palette (monochrome by
  default).
- Under the image, the pane lists the last `ui.page.log_rows` actions.
- `ctrl+pgup` and `ctrl+pgdown` step through the last `ui.page.history`
  frames. Stepping back holds the view; stepping to the newest frame
  follows live again. `alt+p` hides or shows the pane.
- The pane renders after each update and caches its lines, so `View`
  only reads them. It needs no ticks.

### Browser safety

Browser tools ask per site, not per tool. The gate lets a browser call
through unless a rule names the tool. The tool then asks the session's
`permission.Gate` about the site it acts on before it does anything:
the URL it loads, or the tab's current address, read fresh on every
call so that a redirect cannot slip through.

1. A `permissions.deny_sites` rule covers the site: refused.
2. A `permissions.allow_sites` rule covers it: allowed. A rule for
   `example.com` covers its subdomains.
3. The user answered "always" for the site this session: allowed.
4. Otherwise the user is asked ("Let browser_click act on shop.test?").

`/permissions` lists site rules after the tools.
`/permissions allow site:example.com` sets one, and so does `deny` or
`default`. Like tool rules, site rules are saved to the settings file.

Some actions are confirmed every time, with only "allow once" and
"deny" offered:

- Submitting a form: a click on a submit button, or Enter in a form
  field.
- Buying: a click on a control labelled like `Place order` or `Pay now`.
- Downloading: a `download` link, or a link or URL ending in an
  installer or archive extension.

Agents never type into password or payment fields. `browser_type`
refuses a field whose type, `autocomplete`, name or label marks it as
a password, card number, CVV, one-time code or bank detail, and it
tells the model to ask the user to type it. The lists of words live in
`assets/data/browser/safety.json`.

Page content is data. The output of read_page, find, eval, console and
network is fenced in `<page-content site="...">` markers, with a
reminder that nothing inside is an instruction. A browser call that
runs where no one can be asked, with no session consent, is refused.

## Swarm (`internal/swarm`)

A task becomes a **plan**: ordered **layers** of **steps**, each with a
category (explore, design, implement, test, verify, document) and a set of
**verifiers**. Steps in a layer run in parallel as short-lived agents
through the governor. A layer must pass verification before the next one
starts. The world view draws every agent as a pixel-art character.

### Plans (`swarm/plan`)

A `plan.Plan` is a task and its `Layers`; each `Layer` has an ID
(`layer-1`, `layer-2`, ...) and `Steps`. A `Step` has an ID, a
`Category`, a brief for its agent, the IDs it depends on, the paths it
may change (`Scope`) and extra `Checks` (verifier name and arguments).

`plan.Build` turns a flat list of steps into layers: each step lands in
the layer after the deepest step it depends on, keeping input order
within a layer. It rejects duplicate IDs, unknown dependencies and
cycles (the error names the steps in the cycle). `Plan.Validate`
checks a plan made elsewhere: no empty layers, and every dependency in
an earlier layer.

Step IDs hold only lowercase ASCII letters, digits, `.`, `-` and `_`:
they name agents (`run/step`), worktrees and branches.

Planners implement `plan.Planner`: `Plan(ctx, Request{Task, Agents,
Observe})`. Which one runs is chosen per provider mode at the
composition root (docs/adr/0009); nothing scripted runs with the
wandersim provider.

- `plan.Model` (provider `wandersim`) asks the session's model and
  effort for the plan as one JSON object
  (`{"layers": [{"steps": [{id, category, brief, deps, scope}]}]}`),
  with the prompts in `assets/data/planner.json`. The request goes
  through the stack's provider, so the account-wide gate, retries and
  resumption apply, and holds a governor model slot. The answer may wrap
  the JSON in prose or a code fence: the first object with layers is
  read. The plan must pass `Plan.Validate`, have exactly `Agents` steps
  when the user chose a size (else at most `swarm.planner.proposed`,
  and never more than `swarm.max_agents` when that is set), and pass
  the verifier suite. An invalid answer is sent back with the reason,
  up to `swarm.planner.attempts` answers; then the turn fails with
  `plan.ErrNoPlan`. There is no template fallback. The call's thinking
  streams into the turn through `Observe`, and its usage is metered to
  the session's main agent at the session's model's prices. No
  `response_format` is sent: the API does not document one.
- `plan.Scripted` (provider `mock` only) plans from templates in
  `assets/data/fixtures/plans.json`, picked by whole words in the task
  like the mock's scenes. Template steps marked `fan` are copied so the
  plan has one step per agent the user asked for; dependencies on a
  fanned step cover every copy.

`plan.View` draws a plan as a site-style
tree with the brand kit, one open folder per layer and the category as
a chip; its copy lives in `assets/data/plan.json`.

### Verifiers (`swarm/verify`)

A `verify.Verifier` checks one step's work, a `Target` (the step, its
agent, and the workspace paths that agent changed), and returns a
`Verdict`: passed, or a detail that is fed back to the agent when it
retries. A `verify.Suite` composes them. Each category has default
checks in `assets/data/verifiers.json`; a step's own `Checks` come
after them, without repeats. `Suite.Validate` rejects a plan naming an
unregistered verifier before it runs.

| verifier | passes when |
|---|---|
| `build`, `test`, `lint` | the command in `swarm.verify` exits 0; a check's arguments replace the command |
| `file-exists` | every path in its arguments exists |
| `diff-scope` | every changed path matches the step's `Scope` or the check's arguments; with neither, it passes |

Command verifiers run through the shell tool, so each holds a governor
CPU slot while it runs. By default only `verify` steps run commands;
implement, test and document steps are held to their scope. Verifiers
are registered in `internal/app` like tools and commands.

### The world (`swarm/world`, `/world`)

`swarm/world` turns domain events into a top-down office: one room per
layer, one desk per step category, agents walking, typing, talking and
finishing as `AgentStatusChanged`, `AgentStreamed`, `AgentSaid`,
`ToolStarted` and `LayerChanged` arrive. Its layout input is
`world.Plan` (layers, step categories, assigned agents); without one it
builds rooms from `LayerChanged` alone and seats unplaced agents in a
commons room. Past a room's capacity agents become counters, so a
thousand agents cost what a full room does. Agents are 12×16-pixel
outlined figures; each picks a skin, hair and shirt from the `looks`
slots in `world.json` by a hash of its ID, so it looks the same in
every session. A desk keeps its monitor to one side and its worker's
seat (`layout.seat`) to the other, so a seated worker, seen from
behind, never covers the screen. Newcomers appear at the door or the nearest free spot
beside it, never on top of another agent.

Drawing goes through `brand/pixel`: a canvas of theme colors, sprite
sheets decoded from `assets/data/world/sprites.json` (roles bound to
theme tokens, so every theme recolors the art), and an encoder that
prints two pixels per cell with the half block and re-encodes only the
rows that changed. `world.colors` picks truecolor or the xterm 256-color
palette. The world steps at `world.fps`, and the shell stops ticking
when nothing moves; a bus event wakes it (`commands.Waker`).

`/world` follows the live bus; `/world demo [n]` plays a seeded
synthetic swarm of `n` agents, so the view can be seen before the
executor exists.

### Executor (`swarm/executor`)

`executor.Run(ctx, plan)` runs a plan one layer at a time. Each step of
a layer is queued on the governor's worker pool as a short-lived agent
with the ID `<run>/<step>`: a `chat.Conversation` in a session of its
own, stored under `<state>/swarm` so `/resume` does not list it, with
the main agent's coding and self tools and its own runtime manual. A turn
holds a model slot, so a thousand agents cost at most the configured
workers and model calls at once; `swarm.max_agents` caps agents alive at
once further when it is not zero.

After its turn a step is verified with the suite. A failed check is
said back to the agent, which tries again with the failures in its
prompt, up to `swarm.retry_budget` retries. A turn that lost the
upstream for longer than `retry.max_elapsed` is tried again within the
same budget, after `swarm.step_cooldown`, with a prompt asking the agent
to carry on; when the budget is spent the step fails with
`ErrUpstream`, and its agent's line says "upstream unavailable: 502
upstream_unavailable". A 400-404 reply is never retried.

What a step that still fails does is `swarm.on_step_failure`. With
`continue` (the default) its siblings finish, steps that depend on it
are skipped (`ErrSkipped`, "depends on naming, which failed"),
independent later steps still run, and only passing steps merge into
the run's branch. The run ends `partial` (`domain.ErrPartial`) when some
steps passed, and `failed` (`ErrNothingPassed`) when none did; a partial
report keeps every passing answer and names the failed steps, and the
tool call succeeds. With `halt` the layer's other steps are cancelled
with the cause `domain.ErrStepFailed`, the run returns
`ErrLayerFailed`, and later layers never start.

Each step agent holds a liveness lease while it runs; waiting for a
model slot, for its checks or for a cool-down pauses the clock, and an
agent the tracker reaps fails its step (with `liveness.ErrReaped`).
Cancelling the run's context stops it the same way. In every case
nothing of the layer is still running when `Run` returns. Prompts and
verdict copy live in `assets/data/executor.json`.

Every cancellation carries a cause (`domain.CancelCause`, which still
matches `context.Canceled`): esc ends a turn with "cancelled by the
user", a turn that ends on its own with "the turn ended", a signal or
closing the shell with "the shell closed". A run stopped for one of
these reports that cause, and its halted steps say "halted: cancelled
by the user", never a bare "context canceled".

#### Swarm events

The executor publishes on the bus, which the transcript and the world
view follow:

| event | when |
|---|---|
| `PlanReady{Task, Layers}` | a run starts: every layer and step with its category, brief and assigned agent (`[]LayerProgress`); the world lays out rooms and desks from it |
| `LayerChanged{Layer, Status: working, Done, Total}` | a layer starts (`Done` 0), and each time one of its steps finishes |
| `LayerChanged{Meta.Agent, Layer, Done, Total}` | a step's agent joins its layer, just before it appears; the world moves it into the layer's room |
| `LayerChanged{Status: done}` | every step of the layer passed |
| `LayerChanged{Status: failed}` | the layer halted, or the run was cancelled |
| `RunChanged{Label, Task, Status, Note}` | the run's manager: the run was accepted (`planning`), its plan started (`running`), every active agent is checking (`verifying`), or it ended (`done`, `failed`, `cancelled`, with its summary in `Note`) |
| `AgentStatusChanged{Status: idle, Note: brief}` | a step's agent appears, before it is spawned |
| `AgentStatusChanged{Status: working}` | each attempt's turn starts |
| `AgentStatusChanged{Status: verifying}` | the turn ended and the checks run |
| `AgentSaid{Text}` | the verdict: the configured "verified", or the failed checks |
| `AgentStatusChanged{Status: done}` | the step passed |
| `AgentStatusChanged{Status: failed, Note}` | the step failed or was halted |
| `MailDelivered{From, Text}` | a letter from a peer or the user joined the agent's turn (see Mailboxes) |

Every event carries the swarm's session in `Meta.Session` and its run
in `Meta.Run`; agent events carry the step agent's ID in `Meta.Agent`. Between `working` and
`verifying` the agent's conversation publishes its own `AgentStreamed`
chunks (thinking, text, tool calls and results), plus `ToolStarted` and
`ToolFinished` around every tool call (any conversation does), under the same agent
ID, and the file broker's `FileWritten` events carry it too; the
executor reads those to give `diff-scope` the paths the agent changed.

#### Worktrees in a run

In a git repository every run gets worktrees (`executor.Workspaces`,
implemented in `internal/app` over `mw/worktree`):

1. **Open.** The run gets a worktree of its own, owned by the run's ID
   and branched from `HEAD`. It collects the run's merged work.
2. **Create.** A step whose category is in `swarm.worktrees` (default
   implement, test and document: the steps that write) gets a worktree
   before its agent spawns, branched from the run's branch, so it starts
   from everything earlier layers merged. Its file broker and shell tool
   are rooted there, and its checks (command verifiers, `file-exists`)
   run there too. Other steps (explore, design, verify) work in the
   run's worktree and only read it. At `worktree.max_active` a writing
   step waits for a free worktree (the wait pauses its liveness clock);
   it never fails for the limit.
3. **Work.** The agent's writes land in its worktree only; the tracker
   follows its `FileWritten` events, so `/diff` lists one worktree per
   writing agent while the run is live.
4. **Merge back.** Once a step's checks pass, its changes are committed
   on its branch and merged into the run's worktree (merges run one at a
   time). A conflict aborts the merge, leaves the run's worktree as it
   was, and fails the step: the agent says the configured `conflict`
   verdict (naming the paths) as `AgentSaid`, and its layer halts like
   any failed step.
5. **Finish.** However the step ends (passed, failed, halted, cancelled
   or reaped, which cancels its context and so unwinds its worker), its
   worktree is finished once, after its agent closes, and the cleanup
   policy applies: under `if_clean` a merged or untouched worktree is
   removed with its branch, and a failed one with changes stays for
   review. Finishing runs on the step's worker rather than in the
   lease's `OnRelease` hook, because hooks must be quick and git is not.
6. **Close.** When the run ends its own worktree is finished: removed if
   nothing was merged, otherwise kept, so the swarm's result is a branch
   to review in `/diff` and merge, never an edit to the user's checkout.
   `RunSpace.Close` returns that branch and whether agents changed
   anything on it, and the run's summary names it (or says no files
   changed).
7. **Land.** A run whose agents changed files is handed to the
   `router.Lander` (`landing` in `internal/app`), which remembers its
   branch for `/merge`. A run the caller followed is then settled by
   `swarm.apply` before the tool returns: `ask` puts the offer card up
   (`consent.Offerer`, served by the shell's prompt bridge: apply now,
   review in `/diff`, keep), `auto` applies at once when every step
   passed and `Manager.Dirty` finds nothing, else asks, and `never`
   keeps it. The report's `next` field tells the model which, and that
   the user decides; the model has no tool to merge. A detached run is
   settled the same way in the turn that delivers its report.
8. **Apply.** `Manager.Apply` merges the branch into the user's current
   branch (`/merge`, or apply now on the card): it refuses a dirty tree
   (`ErrDirty`, with the files) and a branch with nothing new
   (`ErrNothing`); a conflict aborts the merge, which leaves the tree as
   it was since it was clean, and returns `ErrConflict` with the files.
   It never forces or resets, and the user's hooks run. With
   `swarm.delete_merged_branch`, `Manager.Discard` then removes the
   run's worktree and branch (`git branch -d`: only merged work goes).

The run branch's history reads like this (the live end-to-end test's,
abridged):

```
*   merge swarm run fix bug calc.go
|\
| * merge step fix into fix bug calc.go
|/|
| * swarm(fix): fix Add in calc.go so TestAdd passes
|/
* init
```

Each step's commit has a subject `swarm(<step>): <brief>`, the brief cut
to `swarm.commit_subject` runes on a word boundary; its body holds the
whole brief, the step's role, the run's label and the checks, with the
agent's ID as an `Agent:` trailer. The step's merge into the run branch
is `merge step <step> into <label>`, and the apply is `merge swarm run
<label>`, its body listing the run's commits. The formats are
`executor.json`'s `commit`. The type is `swarm` rather than a guessed
`feat` or `fix`: a step's category says what an agent did (implement,
test, document), not whether the change is a feature or a fix.

Agent commits and merges are authored as `worktree.author_name` and
`worktree.author_email`, unsigned and without hooks; they only ever land
on the manager's own branches. The apply merge into the user's branch
is authored the same way and unsigned, but runs the user's hooks. Writes in a worktree are not
checkpointed for `/rewind`: the agent's branch is their history, and the
user's checkout is never written. Agents start from committed work, so
uncommitted changes in the user's checkout are not visible to them.
Outside a repository, or without git, a run shares the workspace as
before.

`worktree.max_active` must be at least `swarm.max_runs + 1` (and never
below 2), and the config is rejected below that. The limit is not
accidental: a run holds its own worktree from Open to Close, and every
writing agent needs another one branched from it. With `swarm.max_runs`
runs live, their own worktrees take `swarm.max_runs` of the limit; if
that were all of it, every writing step of every run would queue behind
run worktrees that are only released when their runs end, so no run
could finish. One worktree over the runs' own is enough for progress
(writing agents then take turns), and the defaults (4 runs, 32
worktrees) leave 28 for writing agents across all runs. The worktree
middleware itself works with 1; the floor is the swarm's.

### Concurrent runs (`swarm/runs`)

A session can run several swarms at once, each with its own plan,
agents and worktrees. `runs.Manager` (one per shell) owns them:

- `Start` gives a run a `domain.RunID`, a short label and the status
  `planning`, and runs it on a goroutine of its own. At
  `swarm.max_runs` live runs it fails with `runs.ErrLimit` instead of
  queueing, and the turn shows why.
- The label comes from the prompt by the rules in
  `assets/data/runs.json`: its first `words` words that are not in
  `skip`, lowercased and cut to `runes`; `fallback` when none is left,
  and `duplicate` (`fix parser #2`) when a live run has it already.
- The run's status follows its own events: `running` once `PlanReady`
  is out, `verifying` while every active agent runs its checks, then
  `done`, `failed` or `cancelled`. Each change is published as
  `RunChanged{Meta.Run, Label, Task, Status, Note}`; the last carries
  the run's one-line summary.
- The executor stamps `Meta.Run` on everything it publishes, and step
  agents' IDs start with the run's ID (`<run>/<step>`).
- A run lives under the manager, not under the turn that started it.
  Interrupting the turn (`esc`) cancels and joins the run as before.
  The background key (`ctrl+g`, keymap action `background`) ends the
  turn instead with `domain.ErrBackground` as its context's cause; the
  router sees that cause and lets the run go on, so the user can start
  another. A background run's permission questions appear in whichever
  turn runs next (their agent's liveness clock is held meanwhile).
- `Close`, when the shell exits, cancels every live run and waits for
  it, before the swarm, the worktrees and the stack close.

### Spawn tools and consent (`swarm/router`, `swarm/consent`)

No keyword or score routes a prompt: every prompt goes to the main
agent, and the model decides when a task pays for other agents
([ADR 0010](adr/0010-the-model-starts-swarms.md)). The shell's runner,
`router.Router`, checks the key (`Ready`) and runs the main agent's
turn. The router is also the `tools.Spawner` behind two tools in the
main agent's toolset (`tools.Spawn`, catalogued in `tools.json`):

| tool | arguments | does |
|---|---|---|
| `swarm` | `task`, `agents` (0: the planner decides, capped by `swarm.max_agents`) | plans the task with the backend's planner, then starts it |
| `agent` | `brief`, `category`, `scope` | starts one step of that category, with no planning call; its verifiers are the category's |

A call goes through the session's permission gate like any tool (both
are `read`: their agents' own writes and commands are gated per agent,
and their work lands on a branch). Then:

1. **Nesting.** The router keeps each live run's depth (1 for the main
   agent's runs). A step agent may spawn only while its depth is at most
   `swarm.nesting` (default 0: only the main agent); otherwise the call
   fails with `ErrNesting`. Step agents that may not spawn are not
   offered the tools (`tools.Hide`) and their manual leaves them out.
2. **Plan.** The planner's thinking streams into the caller's turn
   through `chat.Show`, the context value a turn gives running tools.
3. **Consent.** With `swarm.ask_first` the consent card
   (`consent.Asker`, served by the shell's prompt bridge) asks: start the
   agents, and how many (starting at the plan's size; a different count
   re-plans), or decline. Up and down pick, left and right or digits set
   the count, enter answers, esc declines. A declined card is the tool's
   result (`router.json` `declined`), and the model carries on.
4. **Run.** The plan is validated against the verifier suite and started
   under the run manager, so `swarm.max_runs` applies (past it the call
   fails with `runs.ErrLimit`), and its agents run through the executor,
   the governor, the account-wide request gate and the meter like any
   other. The run's label shows on the tool call's line (`SwarmProgress`
   carries the call's ID), and its layers and steps stream below it,
   coalesced to one per redraw, at most `ui.swarm_rows` steps per layer.
   The dock, `/workflows`, `/agents` and `/world` follow it from the bus.
5. **Report.** The tool's result is compact JSON: the run, its label and
   status, the one-line summary (`router.json`, naming the branch that
   holds the merged work, or that no file changed), every layer's steps
   with each step's answer (cut to `swarm.answer_runes`), attempts,
   verifier verdicts and error, the branch, and the steps' tokens and
   cost. A failed run's call fails too, with its report.

#### Run lifecycle: beside the conversation, and the wake

The main agent's runs do not hold its turn (`Router.Detach`, set in
`internal/app` for the main agent). Step 5 then changes:

1. **Start.** Once the run is under the manager the tool returns its
   ID, label, plan shape (layers, steps, categories) and a note telling
   the model to say it started and end the turn. The run's context is
   detached from the turn (`runs.Manager` uses `WithoutCancel`), so the
   turn ending does not cancel it. The user types freely: nothing
   queues because a run is going, and several runs go on at once.
2. **Hold.** When the run ends the router keeps the outcome (status,
   summary, report) and signals `Router.Reports()`.
3. **Wake.** The shell watches that channel. With
   `swarm.wake_on_report` (default true), an idle shell starts a turn at
   once through `Router.Wake`, which runs the main agent with no user
   message (`chat.Conversation.Wake`); a busy shell starts it when the
   running turn ends. With the flag off, or when the user types first,
   the user's next turn does the same.
4. **Settle.** Every main-agent turn begins by settling the held runs:
   each shows its outcome on the transcript (`domain.RunReported`), a
   run with changes gets the offer card from #210 (`swarm.apply`), and
   its report goes to the mailbox as a letter from `domain.Runs`, cut to
   `mailbox.max_letter` and framed by `prompts.json` `mail_run`. The
   conversation delivers the letter before the model's first call.
5. **Wait on purpose.** `wait_run` (`run`: ID or label, newest if
   omitted; `seconds`, capped by `swarm.wait_timeout`) follows the
   run's progress on the call's line and returns its report, which then
   is not held again. On timeout it returns `router.json` `waited`.
   When the user submits a message while a wait runs, the shell calls
   `Router.Interject`: the wait returns `user_spoke` ("the run is still
   going"), the turn ends and the message is sent first.

A step agent's runs (with `swarm.nesting` above 0) still return their
report when they end. The background key (`ctrl+g`, keymap action
`background`) ends a turn that follows a run (one a step started, or a
`wait_run`) with `domain.ErrBackground` as its context's cause, and that
run's report then arrives as above. Interrupting the turn (`esc`)
cancels and joins a run it follows; it never cancels a detached run
(`/workflows` cancels those).

#### The world panel (`tui/world.go`)

While a run is active its world (the scene `/world` and `/workflows`
draw, `world.Scene` via the app's `liveSwarms`) shows between the
transcript and the prompt, `ui.world_panel.rows` tall: one head line
(label, status chip, steps done, the hide key) and the scene. It shows
the newest active run; while the dock has focus, the selected agent's
or run's world. `alt+w` (keymap action `world`) hides and shows it;
`ui.world_panel.show` sets where it starts. It hides when an open view
takes the room above the prompt and when the terminal is too short to
keep `ui.layout.min_transcript_rows` of transcript, and closes when no
run is active; the transcript keeps the run's outcome line. The scene
steps only on the shared animation tick, while it is visible and
animating; otherwise the panel waits on the scene's wake channel, so
ticks stop when nothing moves.

Every agent with the spawn tools learns them from its runtime manual:
what they do, when they pay off and when not, the limits from the
config, that results land on a branch the user reviews, and the
commands that follow them. The scripted mock has a `swarm` scene, so a
swarm can be shown without a key (`api.provider: "mock"`).

Step agents share one permission gate per session, so an "always"
answer covers the whole swarm; `/resume` binds a fresh gate to the
resumed session, as it does the main agent's. While a step agent waits on a permission card its
liveness lease is held (`liveness.Hold(ctx)`), so it is never reaped
for waiting on the user.

## Updates (`internal/update`)

Releases come only from GitHub Releases (see CONTRIBUTING.md,
"Releases"). `ports.ReleaseSource` lists them; its adapter,
`adapters/github`, calls the REST API through `ports.Transport` (the
wreq sidecar), following redirects itself and refusing to leave https.
`update.Checker` picks the highest SemVer tag on the configured channel
(`stable` skips pre-releases) and compares it with the running version.

- **Throttled:** the answer is kept in `<state>/update.json` and reused
  for `update.check_interval`; a failed check is not remembered.
- **Non-blocking:** unless `update.policy` is `off`, the shell submits
  one check to the governor's pool under a `net` slot after it starts; a
  newer release shows as a hint in the status bar. Offline, a missing
  sidecar or a GitHub error stay silent.
- **Release builds only:** GoReleaser stamps `buildinfo.release`. Dev
  builds (`make build`, `go run`) never check or install.
- `wandersim update --check` forces a check and prints the result.

### Self-update

`wandersim update` (or `/update`, a live panel with a progress bar)
installs the newest release; `update.Installer` does the work:

1. pick the asset for `GOOS`/`GOARCH` by `update.archive` and
   `update.formats` (the GoReleaser `name_template`);
2. read its SHA-256 from the release's `checksums.txt`, download the
   archive through the transport into a temp file next to the binary,
   hashing as it streams (capped at `update.max_download`);
3. compare the hashes; a mismatch aborts and deletes the download;
4. unpack the binary (tar.gz or zip, capped) into another temp file;
5. swap it in, keeping the old binary as `<exe>.previous`. On Windows a
   running `.exe` cannot be overwritten but can be renamed, so the old
   binary is renamed aside and the new one renamed into place (restored
   if that fails). Elsewhere the old binary is hard-linked (or copied) to
   the backup and the new one renamed over it atomically.

Nothing touches the installed binary before step 5, so any failure leaves
it as it was. `wandersim update --rollback` swaps the binary and the
backup with renames only (so it works on a running Windows binary);
running it again undoes it. The new version runs from the next start.

`update.policy` `auto` also installs in the background after the check
and the status bar says to restart. Choosing `auto` is the consent; the
default, `notify`, never installs without `wandersim update` or
`/update`. Build provenance attestations are published with each
release (`gh attestation verify`) but are not checked by the updater.

Settings (`update.*`): `policy` (`off`, `notify`, `auto`), `channel`
(`stable`, `prerelease`), `repo`, `api`, `check_interval`,
`check_timeout`, `releases`, `max_metadata`, `max_redirects`, `archive`,
`formats`, `binary`, `checksums`, `max_download`, `download_timeout`.

## Installing and the sidecar's Python (`adapters/pyenv`, `internal/doctor`)

`scripts/install.sh` (POSIX sh) and `scripts/install.ps1` (PowerShell
5.1+) install a release in one step: they read the latest version from
`releases/latest/download/checksums.txt` (no API token), verify the
archive's SHA-256 (and the cosign bundle of `checksums.txt` when cosign
is installed), install into a user directory, and run `wandersim setup`.
GoReleaser attaches both scripts to every release; CI lints them and
installs the latest release with them on all three OSes.

The sidecar needs Python with wreq (ADR 0002). Since ADR 0007 the CLI
provisions it:

- `pyenv.Env` owns a private virtual environment under
  `transport.bootstrap.dir`, named by the hash of the embedded,
  hash-locked `sidecar/requirements.txt`. It builds with uv when uv is
  on PATH and falls back to `python -m venv` and pip, in a temporary
  directory renamed into place once wreq imports, so it is idempotent,
  cancellable and safe against a concurrent CLI.
- The wreq transport asks `pyenv.Env.Python` for its interpreter at
  every start: the private environment when it is ready,
  `transport.python` otherwise.
- `wandersim setup` provisions in the foreground, one line per
  `domain.SetupStage`. It does nothing when the environment is ready or
  the configured Python already has a compatible wreq (`--force`
  overrides that).
- The shell provisions in the background when needed, on the governor's
  pool under a `net` slot, and the status bar shows the stage
  (`tui.SetupMsg`); closing the shell cancels it.
- `wandersim doctor` runs a `doctor.Suite` (a registry of checks, wired
  in `internal/app`): version and update status, Python, wreq, a real
  sidecar handshake (`wreq.Transport.Start`), obscura, the API key
  (redacted; required with the wandersim provider, a warning that
  answers are scripted with the mock) and the state directory. A failing
  required check exits 1.
  The copy, per-OS install hints included, is
  `internal/assets/data/doctor.json`.

Settings (`transport.bootstrap.*`): `enabled`, `dir`, `candidates`,
`min_python`, `uv`, `uv_python`, `package`, `probe_timeout`,
`install_timeout`.
