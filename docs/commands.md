# Commands

`// type / to open the palette`

| command | what it does | issue |
|---|---|---|
| `/model` | pick a model from the catalogue tree | #24 |
| `/resume` | reopen a past session | #25 |
| `/loop` | run a prompt on an interval, or self-paced | #26 |
| `/btw` | side question that stays out of the main context | #27 |
| `/usage` | tokens, cost and live resource meters | #28 |
| `/clear` | start a fresh context | #29 |
| `/compact` | summarise the context; also automatic at a threshold | #30 |
| `/config` | edit settings | #31 |
| `/color` | switch theme: mono, forest, ember | #32 |
| `/rename` | rename the session | #33 |
| `/context` | visualise context window usage | #34 |
| `/effort` | set reasoning effort | #35 |
| `/goal` | set a goal the agent keeps in view | #36 |
| `/mcp` | manage MCP servers | #37 |
| `/permissions` | manage allow and deny rules | #38 |
| `/rewind` | roll back conversation and file edits | #39 |
| `/prompts` | write system prompts and pick one per model | #80 |
| `/help` | list commands, or describe one | #23 |
| `/world` | watch the swarm work as a pixel-art world | #45 |
| `/update` | install the newest release, with live progress | #69 |
| `/diff` | every worktree's changes, live, like a pull request | #74 |
| `/agents` | every agent, live: watch one work and talk to it | #76 |
| `/login` | sign in with your wandersim API key | #156 |
| `/logout` | forget the saved API key | #156 |
| `/status` | every setting in effect, with where it came from | #174 |
| `/workflows` | every swarm on one screen: its world, each agent, a step into any | #172 |
| `/kill [id]` | stop a command an agent started, after asking | #173 |
| `/merge [run]` | apply a finished swarm run's branch to your checkout | #191 |

## Subcommands

Outside the shell, `wandersim` takes a subcommand (`wandersim --help`
lists them; the text is `internal/assets/data/usage.txt`):

| subcommand | what it does |
|---|---|
| `wandersim` | start the interactive shell |
| `wandersim setup [--force]` | provision the Python environment the network sidecar runs in (docs/adr/0007), then install the pinned obscura browser when none is found (docs/adr/0005); the installers run it |
| `wandersim doctor` | check version, Python, wreq, the sidecar, obscura, the API key and the state directory; exits 1 if a required check fails |
| `wandersim update [--check \| --rollback]` | install the newest release |
| `wandersim --version` | print the version |

## The palette

Typing `/` opens the palette above the prompt. It fuzzy-matches as you
type: matches at the start of a name rank first, then runs of
consecutive letters. It lists every match: at most `ui.palette_rows`
show at once, the window follows the selection, and the title shows
where the selection is (`11/22`) when some matches are out of view.

| key | does |
|---|---|
| `↑` `↓` | move the selection bar, wrapping at the ends |
| `pgup` `pgdn` | move it a page, stopping at the ends |
| `home` `end`, `ctrl+home` `ctrl+end` | move it to the first or last command |
| mouse wheel | move it by `ui.scroll_step` while the pointer is over the palette |
| `tab` | complete the selected command |
| `enter` | run it, or complete it if it needs arguments |
| `esc` | close the palette |

A click also runs a command. Arguments follow the name. Quote one that
has spaces, or let it run to the end of the line when it is the last
text argument: `/rename my new name`.

## While an answer runs

`enter` never blocks and never drops a message. While a turn (or a
swarm run, or a command's stream such as `/compact`) runs, `enter`
queues the prompt instead. The queue shows numbered above the prompt;
when the turn ends, its messages go in order, each as its own turn.

| key | does |
|---|---|
| `enter` | queue the prompt |
| `ctrl+enter`, `alt+enter` | interrupt the turn and send the prompt now, ahead of the queue; on an empty prompt, interrupt and send the next queued message |
| `up` on an empty prompt | take the last queued message back into the editor |
| `ctrl+x` | drop the last queued message |
| `alt+x` | clear the queue |
| `esc` | interrupt the turn; the queue stays |

Decisions:

- **Failure stops the queue.** A turn that fails or is interrupted
  keeps the rest queued (`ui.queue.drain: "success"`); `enter` on an
  empty prompt resumes it. `"always"` sends the next message after any
  turn. Send-now always goes on: its own interrupt does not hold the
  queue.
- **Send-now is the interrupt.** It takes the same path as `esc`, so the
  partial answer stays in the transcript marked interrupted.
- **Up takes back before it recalls.** On an empty prompt, `up` pulls
  the last queued message while the queue has any; after that it walks
  the history as before. A pulled message queues again at the end.
- **Commands.** Most commands run at once; the few that would cut into
  the conversation wait. See [Commands while a turn runs](#commands-while-a-turn-runs).
- **Shell state only.** The queue is not written to the transcript
  until each message is sent, and it does not survive a restart:
  sessions are config plus the on-disk transcript, and a message that
  was never sent is not part of either. Quitting drops it.
- **Bounds.** At most `ui.queue.max` messages wait (a full queue keeps
  the draft and says so); `ui.queue.rows` of them show.
- **Keys.** `ctrl+enter` needs a terminal that reports it: Windows
  Terminal and conhost do (Bubble Tea reads Windows console input
  records), as do terminals with the kitty keyboard protocol. Others
  send plain `enter` or `ctrl+j`; use `alt+enter` there (Windows
  Terminal keeps `alt+enter` for full screen unless you unbind it).
  `shift+enter` and `ctrl+j` still insert a new line; `alt+enter` moved
  from new line to send-now.

### Commands while a turn runs

Every command has a `class` in `commands.json`, and the catalogue does
not load without one:

- **`instant`** runs at once, any time. It does not send to the main
  conversation, and it changes neither its history nor the running
  turn's settings.
- **`after_turn`** waits for the turn to end, then runs in order with
  the queued prompts. While a turn runs, the palette tags it with a dim
  "waits for the turn", and so does its row in the queue.

Typing `/` while busy opens the palette as usual. A view that fills the
screen (`/workflows`, `/agents`, `/world`, `/status`…) opens over the
running turn, which keeps streaming underneath; `esc` closes the view
and leaves the turn alone. A line that names no command runs at once,
so its error shows straight away. Send-now (`ctrl+enter`) still
interrupts the turn and runs an `after_turn` command ahead of the queue.

The running turn reads its settings once, when it starts
(`control.Controller.Send` snapshots model, effort, system prompt and
goal). So a command that changes settings is safe mid-turn: the change
takes effect from the next turn, and the running one finishes as it
started.

| command | class | why |
|---|---|---|
| `/help` | instant | prints the catalogue |
| `/status` | instant | a view of the settings in effect |
| `/usage` | instant | a live view of the spend and meters |
| `/context` | instant | a view of the last request's footprint |
| `/config` | instant | edits the settings file, which the next launch reads; the form is a view |
| `/workflows` | instant | a view; opens over the turn |
| `/world` | instant | a view; opens over the turn |
| `/agents` | instant | a view; a message to an agent goes to that agent, not the main conversation |
| `/diff` | instant | a view of the worktrees |
| `/permissions` | instant | a rule change applies from the next tool call, which is what you want while a turn keeps asking |
| `/kill` | instant | stops an agent's command after asking; the turn sees the command end as it would on its own |
| `/merge` | instant | applies a finished run's branch to the checkout; the main conversation's history is untouched |
| `/btw` | instant | a side question: its answer streams beside the turn, in its own entry, and is never stored |
| `/color` | instant | repaints the shell |
| `/prompts` | instant | the running turn keeps the system prompt it started with; edits apply from the next turn |
| `/mcp` | instant | a view of the servers |
| `/login` | instant | the key is read per call; the running turn's next call uses the new key |
| `/logout` | instant | the same: the next call runs without the key |
| `/update` | instant | installs the next release beside the running binary; nothing restarts mid-turn |
| `/goal` | instant | the goal rides in the system prompt, which the turn reads once; it applies from the next turn |
| `/model` | instant | the turn keeps the model it started on; the next turn uses the new one. The footer shows the new model at once |
| `/effort` | instant | the same as `/model`, for reasoning effort |
| `/rename` | instant | changes the session's metadata, not its history; the store serialises the write with the turn's |
| `/compact` | after_turn | replaces the context the turn is building on |
| `/clear` | after_turn | marks a fresh context in the history |
| `/rewind` | after_turn | rolls history and files back under the running turn |
| `/resume` | after_turn | swaps the session the turn writes to |
| `/loop` | after_turn | sends prompts to the main conversation |

A side question asked while a turn runs streams as an aside
(`commands.Stream{Aside: true}`): `esc` interrupts the turn first, and
once no turn runs, the next `esc` stops the side question. A side
question asked with nothing running streams as a turn, as before.

## Swarms

No command and no keyword starts a swarm: the agent does, with its
`swarm` or `agent` tool, when it judges the task worth it or you ask
for one in your own words (see
[architecture](architecture.md#spawn-tools-and-consent-swarmrouter-swarmconsent)).
The tool call's line names the run, and its layers and steps stream
under it.

| key | does |
|---|---|
| `enter` on the consent card | start the agents (`swarm.ask_first`) |
| digits, `left` / `right` | set how many; a different count re-plans |
| `up` / `down` | pick start or decline |
| `esc` on the consent card | decline: the agent is told and carries on alone |
| `ctrl+g` while a turn follows a run | send it to the background (a step's run, or a `wait_run`); its report reaches the agent as a message |
| `esc` while a turn follows a run | cancel the run with the turn |
| `alt+w` | hide or show the world panel above the prompt |

The main agent's runs go on beside the conversation: the tool returns
once the run starts and the turn ends, so you can keep talking to the
agent. When a run ends its outcome shows in the transcript and its
report wakes the agent (`swarm.wake_on_report`), at once if it is idle
or as soon as its turn ends. Ask it to wait for a run and it calls
`wait_run`; typing a message ends the wait, and the agent answers you
while the run goes on.

While a run is active its world shows between the transcript and the
prompt (`ui.world_panel.rows` tall, `ui.world_panel.show` to start it
hidden): the newest run, or the one whose agent you select in the
thread list. It hides on short terminals and closes when the runs end.
`/workflows` opens the same world full screen.

`/workflows`, `/agents`, `/world` and the dock follow every run,
however it started; `/diff` shows the branch with its merged work.

### Applying a run: the offer card and `/merge`

A run's verified work lands on its own branch; your checkout is not
touched until you apply it. When a run ends with changes (in the turn
that settles its report), `swarm.apply` decides what comes
next:

| `swarm.apply` | after a run with changes |
|---|---|
| `ask` (default) | the offer card asks: apply now, review in `/diff`, or keep the branch |
| `auto` | merges at once when every step passed its checks and your tree is clean, and the card says so; otherwise it asks |
| `never` | keeps the branch; `/merge` applies it |

```
? The swarm “fix bug calc.go” left its changes on
  wandersim/01J9Z/01J9ZRUN. Apply them to your checkout?
  › 1 apply now: merge them into your current branch
    2 review it in /diff first
    3 keep the branch: /merge applies it later
  ↑↓ choose · enter · esc keeps the branch
```

| key | does |
|---|---|
| `enter`, or `1` `2` `3` | apply now (the merge `/merge` makes), open `/diff`, or keep the branch |
| `up` / `down` | pick |
| `esc` | keep the branch |

The card then shrinks to one line saying what happened, and the agent
is told: the branch, whether you applied it, and that the decision is
yours. The model has no tool to merge a branch.

`/merge` applies a run later: `/merge` takes the latest finished run
with changes, `/merge <run>` names one by label (`tab` completes the
labels, again to cycle). It merges the run's branch into your current
branch with a merge commit (`merge swarm run <label>`, its body listing
the run's commits) and reports the new `HEAD` and the files changed.
With `swarm.delete_merged_branch` (default on) the run's branch and
worktree are deleted afterwards; off, they stay. It never forces or
resets anything, and refuses with the reason:

| refusal | what you see |
|---|---|
| uncommitted changes | the changed files; commit or stash them, then `/merge` again |
| the run is still running | merge it once it ends |
| a conflict | the conflicting files; the merge is aborted and your tree left exactly as it was: review the run in `/diff`, or merge the branch in git |
| no changes | your checkout already has every change of the run |

`/merge` knows the runs of the current session. In a workspace that is
not a git repository runs share the workspace, so there is nothing to
apply.

## Adding a command

1. Add its entry to `internal/assets/data/commands.json`: description,
   then args, each with a name, kind (`text`, `choice` or `number`),
   `required`, and `choices` for the choice kind. Set its `class`:
   `"instant"` if it is safe while a turn runs, `"after_turn"` if it
   sends to the conversation or changes its history. Add a row to the
   [class table](#commands-while-a-turn-runs) and to `TestClass`.
2. Implement `commands.Command`. Its `Run` returns an `Outcome`:
   `Notice`, `Listing`, `Submit`, `Quit` or `None`. The shell applies
   the outcome; a command never draws.
3. Register the command in `internal/app` (`newCommands`).

`commands.NewSet` refuses a command without an entry, and an entry
without a command. Validation runs before `Run`. Errors such as a
missing argument, a bad choice or an unknown command show the usage
line.

## Views

A command can return `Open{View}` to show an interactive panel above
the prompt, such as `/model`'s picker. While a view is open it gets
every key except quit. The shell maps keys to `Nav` (up, down, select,
cancel, erase), and typed text goes to `Type`, which list views use as a
fuzzy filter. A view that also implements `Clicker` takes mouse clicks.
When `Nav` reports done, the view closes and its outcome applies. The
cursor and filter that lists share live in `commands.list`, and the
selection bar is `kit.Row`.

Every list scrolls the same way, through `kit.Cursor`: the palette and
each picker that embeds `commands.list` (`/model`, `/prompts`,
`/resume`, `/rewind` and the other choice views) move with `↑` `↓`
(wrapping), page with `pgup` `pgdn`, jump with `home` `end`, follow the
mouse wheel, and show their position (`kit.Position`, `3/42`) when the
list is longer than its window. `/agents` does the same in its list.

A command's own copy (titles, hints, confirmations) lives in its
`messages` in `commands.json` and is read with `Spec.Msg`.

A view that implements `Ticker` is live: while it is open the shell
keeps its animation ticks running and calls `Tick` each frame, and the
view rereads its source at its own pace. `/usage` does this.

## Streams

A command that talks to the model returns `Stream`. The shell runs it
the way it runs a prompt: chunks render live in the transcript, `esc`
interrupts, and after a failure `ctrl+r` reruns the command's stream.
`/compact` uses it to show the summary as the model writes it.

## Context boundaries

The transcript on disk is append-only. `/clear` and `/compact` add a
boundary message instead of deleting anything, and `domain.Context`
cuts a transcript at the last one:

- **clear**: the model sees nothing from before the boundary.
- **compact**: the boundary carries a summary, which stands in for
  everything before it.
- **rewind**: the boundary names a prompt; the context returns to what
  it was just before that prompt, as if nothing after it had happened.

`/compact [focus]` asks the model for the summary, using the prompt in
`internal/assets/data/prompts.json` plus the optional focus. An empty
summary leaves the context as it was. After any turn that leaves the
context fuller than `context.auto_compact_at` (0.85 by default), the
controller compacts automatically. The turn ends with a note of the
token counts before and after.

## Settings

`/config` opens a form of the settings listed in
`internal/assets/data/settings.json`, grouped by section. `enter` flips a
toggle, cycles a choice (models and efforts come from the catalogue),
or edits a value in place: type, then `enter` saves and `esc` cancels.
`/config <key> <value>` sets any setting directly, and `/config <key>`
opens the form at that setting.

Every change goes through `config.File.Patch`. The whole configuration
must load and validate, or nothing is written. The file is
`~/.wandersim/config.json`, written atomically. Changes apply on the
next start. `/model`, `/effort` and `/color` change the running session.

## Sessions

`/resume [query]` lists stored sessions, newest first. Each row shows
the session's name (or first prompt), its age, its message count and
its model. Empty sessions are left out, and the current one has a check
mark. Picking one switches the controller to it: the old session
closes, the new one's model, effort and name become current, and its
transcript replays on screen through the same live entries that
streamed it. Clear and compact boundaries show where they happened. A
running turn blocks the switch (`control.ErrBusy`).

## Loops

`/loop [interval] <prompt>` runs a prompt now and again until it stops.

- With an interval (`/loop 5m check the build`), each run starts that
  long after the previous one started, or straight after it ends if it
  ran longer. Intervals under `loop.min_interval` are refused.
- Without one, each run starts `loop.self_paced_gap` after the
  previous one ends.

A line above the prompt shows the run count and when the next run
starts. A loop ends with `/loop stop`, after `loop.max_runs` runs, or
when a run fails or is interrupted. The shell owns the schedule: wake-ups
are Bubble Tea ticks, and a stale one from a stopped loop does nothing.

## Side questions

`/btw <question>` asks something without derailing the work. The model
answers over the current context, with no tools. The answer streams like
a turn, but neither the question nor the answer is stored, so later
turns never see them. Its tokens are still metered (`Session.Spend`).
`/compact` and `/btw` share `chat.Conversation.Aside`, the one-off
request behind both. A side question asked while a turn runs streams
beside it at once (see [the class table](#commands-while-a-turn-runs)).

## Goals

`/goal <text>` sets a goal for the session. `/goal` alone shows it, and
`/goal clear` removes it. The goal is stored with the session, so
`/resume` brings it back. It rides in every request's system prompt,
framed by the `goal` prompt in `prompts.json`, and it survives `/clear`
and `/compact`. While a goal is set, the header shows it in place of
the session name, cut to fit.

## Permissions

`/permissions` lists every tool with its effect and what happens when
it is called:

- runs without asking: no rule, and the effect is not in `permissions.ask`
- asks first: no rule, and the effect is in `permissions.ask`
- always allowed, or always denied: a rule

`enter` cycles a tool through default, allow and deny. Backspace revokes
an "always" answer given in this session. `/permissions <rule> <tool>`
sets a rule directly (`allow`, `deny` or `default`). Rules apply at once
to every session and are saved to the settings file. A rule that cannot
be saved is rolled back.

## Rewind

`/rewind` lists the prompts in the current context, newest first, each
with how many files have changed since. Picking one returns to just
before it:

1. Files the session changed since then are restored from checkpoints.
   An edited file gets its old content back, and a file the agent
   created is removed.
2. A rewind boundary is appended, so the model no longer sees that
   prompt or anything after it. The screen replays the context as it
   now is.

If the files cannot be restored, the conversation is left as it was.
Checkpoints come from `mw/fsbroker`: before every write or removal, the
broker saves the file's previous content to `mw/checkpoint`, one log per
session under `<state>/checkpoints/`. A rewind's own restores are
checkpointed too, so a later rewind can go back past them.

## World

`/world` opens the swarm world above the prompt: agents as pixel-art
people in a room per layer, at a desk per step category (see
[architecture](architecture.md#the-world-swarmworld-world)). Up and down
pick an agent; the box at the bottom streams what it says, `t` shows or
hides its thinking, and `enter` opens the agent in `/agents` to watch it
closely and talk to it. Messages between agents appear as speech
bubbles over the speaker. `/world demo [n]` plays a seeded synthetic
swarm of `n` agents (bounded by `world.demo` in the config), to see the
view without a real task; its census line starts with `DEMO`, and it
never touches the bus, the roster or the meter. `esc` closes it.

`/world` stays the bus-wide picture: every agent of every swarm in one
world. `/workflows` is the per-swarm screen below, with the same world
for one run beside the list of its agents.

## Workflows

`/workflows` opens a full screen of the swarms this session has run.
It follows the newest running swarm (its *run*, see
[architecture](architecture.md#concurrent-runs-swarmruns)):

- the title names the run's label, status, agent counts, elapsed time
  and cost.
- the run's pixel world, as in `/world`, takes the left side; on
  terminals narrower than `ui.workflows.side_min_width` it sits above
  the list and the list keeps at least `ui.workflows.list_min_rows`.
- the list has one row per agent of the run: status glyph, step, layer,
  status, liveness (`live`, `stale`, `reaped`), elapsed time, tokens,
  cost and what it is doing now. It reads only the rows on screen from
  the roster, so a run of hundreds of agents scrolls as fast as one of
  five.
- `↑` `↓` move through the agents (wrapping), `pgup` `pgdn` page,
  `home` `end` jump to the ends; the wheel scrolls. The selected agent
  is highlighted in the world too.
- `enter` (or a click on the selected row) steps into the agent's live
  focus view, as `/agents <agent>`: watch it, talk to it. `esc` there
  comes back to `/workflows` on the same agent.
- with more than one run, `s` (the `views.swarms` key in `keymap.json`)
  opens the swarm selector over the screen: every run with its label,
  status, agent counts and elapsed time. It takes the keys while open:
  `↑` `↓` pick a run, `enter` shows it, `esc` or `s` closes it. It is
  hidden by default, and with one run the key does nothing.
- `esc` returns to the conversation with nothing lost; the swarms keep
  running, and `/workflows` picks them up again.

With no swarm yet it says how to start one. `/workflows demo [agents]
[runs]` plays several seeded synthetic swarms at once (bounded by
`world.demo` in the config) on a roster of their own, to try the screen
without a real task. Demo runs are named `demo swarm <n>`, their worlds
are marked `DEMO`, and none of it reaches the real roster, `/agents` or
the meter.

## Agents

`/agents` (or `ctrl+a`) lists every agent: the main one and every swarm
step agent, with its status, liveness (`live`, `stale`, `reaped`), layer
and latest note. Type to filter by ID. `enter` focuses one:

- its log streams live: answer text, tool calls with their arguments and
  each result's mark with the last `ui.output.preview_lines` lines of
  its output (through the transcript's output component), status
  changes, and messages to and from it.
  Enter on an empty input shows or hides its thinking.
- the header shows its status, liveness, layer, step category and, when
  it has a worktree, the lines it changed.
- type to talk to it. `enter` writes the message into the agent's
  mailbox; it joins the agent's conversation at its next turn boundary,
  and the reply streams into the log (see
  [architecture](architecture.md#mailboxes)).
- `↑` `↓` scroll the log; `esc` goes back to the list, then closes.
- while the agent works, the working line of a live turn sits over the
  input: spinner, a verb picked by the agent's name, elapsed time, its
  tokens by kind (`↑` in, `↓` out, `∴` thinking) and what it is doing
  (see [brand](brand.md#motion)).

`/agents <agent>` opens focused on one agent, and `/agents <agent>
<message>` only sends the message. From `/world`, `enter` on the
selected agent opens it here.

Everything comes from `mw/roster`, which follows the bus from the
start, so switching agents is instant and nothing is refetched. The
panel redraws only when an event arrives, or each frame while a focused
agent's working line moves.

## Status

Two lines show the session at a glance, and no item shows on both:

- The **mode line**, under the prompt's bottom rule, leads with the
  permission mode: which tool effects ask first (dim), or `asks
  nothing` in the danger tone once nothing does, then `(shift+tab to
  change)`: `shift+tab` opens `/permissions`. After it come how many
  swarms, agents and commands are running, and on the right the thread
  list's hint. This is what changes while you work.
- The **status bar**, the screen's last line, is kept short: by
  default the model, effort, queued messages, cost, the git branch,
  and the context gauge at the right end. The provider shows only when
  something is wrong: `no key` in the error color while no key is set
  and nothing runs, `MOCK · scripted answers` in the error color while
  `api.provider` is `mock`; the API answering normally needs no word.

Items with nothing to say (no queue, nothing running) are hidden. The
API key (redacted, as `domain.APIKey` prints it), the theme, the
workspace (`dir <name>`) and the token total are items too, left out of
the defaults: `/status` and `/usage` show them, and listing them in
`ui.status_bar` brings them back.

`ui.status_bar` and `ui.mode_line` in the config list the items of each
line in the order they show, each with a priority, from the same set
of items; an item listed on both fails validation. When the terminal
is too narrow, the item with the highest priority number goes first
(the permission mode first drops its key hint), until the rest fit.
The mode line's hint goes before any item, except while the thread
list has focus or a kill asks: then the items give way to it.

`/status` (or `ctrl+s`) lists every setting in effect, one per row:
its key, its value and the layer it came from (`default`, `user`,
`project`, `env` or `flag`); the footer names the selected setting's
file. Values under a secret key segment (`env`, `headers`, `token`,
`password` and the others in `assets/data/secrets.json`) show as
hidden. Type to filter by key; `↑` `↓`, `pgup` `pgdn` and the wheel
move through it; `esc` closes it. It is read-only: `/config` edits.

## Diffs

`/diff` opens every checkout the agents work in: your workspace (its
changes against `HEAD`), each agent's worktree (against the commit it
started from), and worktrees left behind by sessions that ended. Each
row shows the owner, a status chip, the branch, a change bar and the
lines added and removed. The list updates as agents write, within a
frame of the write settling.

| where | key | does |
|---|---|---|
| list | `enter`, click | open a worktree's changed files |
| list | backspace | remove an orphan, keeping its branch if it has commits |
| list, files | `pgup` `pgdn`, `home` `end` | move the cursor a page, or to the first or last row |
| files | `enter`, click | open a file's diff |
| diff | `↑` `↓`, mouse wheel | scroll a line (the wheel by `ui.scroll_step`) |
| diff | `pgdn` `pgup`, space `b` | page down, page up |
| diff | `home` `end` | jump to the top, the bottom |
| diff | `n`, `p` | next, previous file |
| any | `esc` | back, then close |

The diff is unified, in the site's window chrome: hunk headers with the
enclosing function, old and new line numbers, and `+` and `-` gutters,
so it reads without color. Added and removed lines take the theme's
`diff_added` and `diff_removed` colors. Binary files and files over
`worktree.diff_max_size` are listed but not rendered. `ui.diff_rows`
sets the diff's height (less when the terminal is shorter; a page is
the rows that show), and `ui.tab_width` how tabs expand. The paging keys
are the shell's `page_up`, `page_down`, `home` and `end` bindings in
`keymap.json` (`top` and `bottom` work too).

## System prompts

Every model runs the CLI's built-in system prompt
(`assets/data/system.md`): who the agent is, how it works, and where it
runs. Prompts the user writes add to it; they never replace it. User
prompts are markdown files, one per prompt, named `<name>.md`:

- `~/.wandersim/prompts` (`prompts.dir`, under the state directory)
- `.wandersim/prompts` in the workspace (`prompts.project_dir`); a
  project prompt wins over a user prompt of the same name

A file may open with front matter between `---` lines carrying `name:`
and `description:`. The rest is the prompt, sent as written right after
the built-in one, before the runtime manual (`swarm/manual`), the
environment block and the session goal (see docs/architecture.md,
"System prompt").

`/prompts` lists the library with a preview of the prompt under the
cursor and says which prompt the current model runs with. `enter`
assigns the prompt to the current model; `enter` on the assigned one
takes it away. Typing filters.

| command | does |
|---|---|
| `/prompts new <name>` | writes a prompt from a template and opens it in the editor |
| `/prompts edit <name>` | opens the prompt's file in the editor |
| `/prompts delete <name>` | deletes it; models that used it lose it |
| `/prompts assign [name]` | gives the current model the prompt; no name takes it away |
| `/prompts default [name]` | the prompt of models without their own; no name clears it |

The editor is `$VISUAL`, else `$EDITOR`, else `prompts.editor` for the
OS. The shell hands it the terminal and rereads the library when it
exits. Assignments (`prompts.assign`, model to prompt) and the default
(`prompts.default`) are saved to the settings file. The prompt follows
the active model, so `/model` and `/resume` switch it too.

A model without a prompt of its own or a default runs the built-in
prompt alone, and nothing warns about it. The former `prompts.dismissed`
setting is ignored, with a warning at startup.

## MCP servers

`/mcp` lists the Model Context Protocol servers in the settings file,
each with a status chip:

- ready: enabled, and its program is on the `PATH`
- not found: enabled, but its program is not on the `PATH`
- remote: enabled and reached over HTTP; not contacted, so unchecked
- off: disabled

`enter` enables or disables the selected server. Backspace asks first,
and a second backspace removes it. The direct forms are:

```
/mcp add <name> [KEY=value...] <command args...>
/mcp add <name> <http(s) url>
/mcp remove <name>
/mcp enable <name>
/mcp disable <name>
```

Leading `KEY=value` words become the server's environment. A name uses
letters, digits, `-` and `_`. Servers live under `mcp.servers` in
`~/.wandersim/config.json`, keyed by name, with `command` or `url`,
`env` and `enabled`. Every change goes through `config.File.Patch` or
`config.File.Unset`, so a definition that does not validate (no command
and no url, both, a url that is not http or https, a bad env name) is
never written.

What connects: nothing yet. `/mcp` manages the definitions and checks
only what it can without starting a server. Running stdio servers and
giving their tools to the agent is later work; a remote server will
connect through the wreq sidecar (`ports.Transport`), never `net/http`.

## Signing in

The CLI talks to [wandersim.lol](https://wandersim.lol) with your
account's API key, the `ws_` key shown once at sign-up and re-rolled on
the dashboard. Until a key is set, nothing runs
([ADR 0008](adr/0008-no-key-fails-loudly.md)): the welcome says so in
the error color, a banner above the prompt points at `/login` and the
key variable (`api.key_env`), the status bar reads `no key`, and every
prompt fails at once with an error card (no API key set, run `/login`
or set the variable, with the sign-up link) before anything is planned
or sent. `/model` still lists the built-in catalogue, marked
unverified. Once `/login` saves a key, the next prompt runs, without a
restart. The scripted mock answers only with `api.provider` set to
`mock`, and the header and status bar then say MOCK.

`/login` opens a masked entry. Paste or type the key: it shows as
bullets, never as text, and it never reaches the prompt or its history.
`enter` checks the shape (`auth.key_prefix`), then asks the API for its
models with the key. Only a key the API accepts is saved, and the
notice shows it redacted (`ws_…1234`) with the number of models it can
use. Running `/login` with a key set replaces it. `/logout` forgets the
saved key.

Where the key lives, first wins:

1. the environment variable `WANDERSIM_API_KEY` (`api.key_env`), as
   the wandersim docs recommend. `/login` warns that it wins over a
   saved key, and `/logout` that it stays until you unset it.
2. the key file `~/.wandersim/api_key` (`auth.key_file`, under the state
   directory), written atomically and readable by you only: mode `0600`
   on Unix, an access list with only your account on Windows.

The key is read on every request, so `/login` and `/logout` apply at
once. It is a `domain.APIKey`, which prints and encodes only redacted:
no log, event, journal entry, transcript or error carries it.

### API errors

When a turn, or a `/login` check, fails with an error from the API, a
card in the conversation says what it means and what to do. The copy is
`api` in `internal/assets/data/text.json`, and the links are
`auth.links`.

| code | the card says |
|---|---|
| 401 `invalid_api_key` | the key is invalid or was re-rolled; `/login` with the key from the dashboard |
| 402 `insufficient_balance` | credit for the prompt plus `max_tokens` is held first; top up, or lower `max_tokens` |
| 403 `account_suspended` | contact support |
| 404 `model_not_found` | `/model` picks a model the API serves |
| 429 `too_many_requests` | retried quietly first; then explains the account's 8 concurrent requests |
| 502 `upstream_unavailable` | retried quietly first; then says the upstream did not answer |
| 503 `model_unavailable` | retried quietly first; then `/model` picks another |
| `model_error` | the model's own message, passed through |
## Threads

Under the mode line, after a blank line, a plain list names every
thread: no box, no headers.

The screen's blocks breathe: `ui.layout.section_gap` blank rows (one by
default) separate the transcript from the prompt's frame, the frame
from the mode line, the mode line from the list, and the list from the
status bar. Inside the transcript, `ui.layout.entry_gap` separates
turns and `ui.layout.block_gap` a turn's thinking, text and group of
tool lines, while consecutive tool lines stay together. On a terminal
too short to keep `ui.layout.min_transcript_rows` of transcript with
the section gaps, those gaps collapse before anything else is cut.

Tool lines read as what they did. `report_status` and
`report_progress` show their message with the state or `done/total` as
a dim tag (`· working`, `· 3/5`); `text.json` `tool_lines` names such
tools and their arguments. A permission granted for the session is a
dim note, `↳ shell always allowed this session`, not a tool line.

### Tool output

Every command's output shows under its call, as in Claude Code:

```
✓ shell go test ./...
  ⎿  … +25 lines (ctrl+o to expand)
     ok  internal/pkg 26
     ok  internal/pkg 27
     ok  internal/pkg 28
     ok  internal/pkg 29
     ok  internal/pkg 30
✗ shell go test ./internal/parse
  ⎿  building
     --- FAIL: TestParse
     exit status 1
✓ shell git add -A
  ⎿  (no output)
✓ grep Render
  ⎿  4 matches
     a.go:3: func Render()
     b.go:9: Render(k)
     c.go:12: // Render paints
     … +1 line (ctrl+o to expand)
```

- While a command runs, its output streams under it: the shell tool
  shows what it wrote every `tools.shell_stream` as `ToolOutputChunk`s
  on the turn. Finished, the call keeps its last
  `ui.output.preview_lines` lines, with a dim `… +N lines` above them
  when there are more. stderr is in the error style, a failed command's
  exit status (or the tool's note, such as a timeout) follows in the
  same style, and a command that wrote nothing says `(no output)`, dim.
- The result holds the output, with which bytes went to stderr and the
  exit status (`domain.CommandOutput`), so a resumed session shows it as
  it was.
- Other tools show a short preview, set per tool in
  `internal/assets/data/output.json`: `from` is `head` (first lines),
  `tail` (last) or `none`; `lines` how many (zero means
  `ui.output.preview_lines`); `summary` leads with a count, such as
  `4 matches` for `grep` or `120 lines` for `read_file`. A tool not
  listed shows no output. A failed call shows its error.
- `ctrl+o` opens the latest call's whole output inline, and folds it
  again. With the thread list focused on a command, it opens that
  command's call instead (or its tail in the list when the call is a
  step agent's). Clicking a call's line does the same. Output longer
  than `ui.output.max_inline` lines opens in a pager above the prompt
  instead: `↑↓ pgup pgdn home end` and the wheel scroll it, and `esc`
  or `ctrl+o` closes it. A command's pager opens at its end.
- Output is cleaned before it shows (`internal/brand/output`): escape
  sequences (CSI, OSC, DCS and the rest, 7-bit and C1) and every other
  control character are dropped, so output can never move the cursor,
  retitle the window or write to the clipboard; a carriage return keeps
  what follows it, as a progress line reads; bidirectional overrides go;
  tabs expand to `ui.tab_width`; a line past `ui.output.max_line_runes`
  is cut with an ellipsis. A running call keeps only the newest
  `ui.output.max_bytes` (still counting the lines it dropped), and the
  pager at most `ui.output.max_lines`.
- Each call's output is rendered once per change, width, theme and fold,
  in a cache apart from its line's, so the spinner's frames do not
  re-render it.

The thread list's command tails and the tool results in `/agents`
show output through the same component.

The prompt's hint sits dim after the caret and a space, never under
it; while an answer runs it names the keys that queue, send now and
stop.

```
────────────────────────────────────────────────────────────────
> fix the flaky test
────────────────────────────────────────────────────────────────

⏵⏵ asks write/exec (shift+tab to change) · swarms 1 · agents 1    down to browse

  ● main
  ( ) general-purpose  Reading API stack construction tests   1m 38s · ↓ 136.7k
  ( ) $ go test ./...  #1 r1/s03                          long · running · 2m 10s
```

- `● main` is the conversation. The filled mark is on the thread you
  are viewing, or on the selection while the list has focus.
- One line per agent of every listed swarm: `( )` (`(●)` when viewed or
  selected), its role (the step's kind of work), what it does now (its
  current tool call or the tail of what it says), and on the right its
  elapsed time and `↓` tokens. A stale or failed agent's mark is in the
  danger tone, with `stale` or `failed` on the right; a finished one
  says `done`.
- With several swarms listed, a dim label line (label, status, agents
  done of all, failed, stale) heads each swarm's agents, which are
  indented under it. With one swarm there is no label.
- One line per command an agent started (`mw/procs`): `$`, the command
  line with secrets masked (`secrets.json` `commands`), its number and
  agent, then `stale` after `processes.stale_after` without output,
  `long` past `processes.long_after`, its state or exit code, and its
  elapsed time.

The list is for work that runs. A finished command stays for
`ui.dock.linger` (a few seconds), dim with `done`; a failed or killed
one stays for `ui.dock.linger_failed`, a little longer, with its exit
code in the error style; then they drop. Swarms follow the same rule.
A command is always one line: its whitespace folds, and a long one is
cut with an ellipsis after at least `ui.dock.command_keep` cells, so
its state and time stay in view. With nothing running, the list is
`● main` alone. It shows at most `ui.dock.max_rows`
lines; past that it shows the lines nearest the selection and a dim
`+N more`. It never pushes the prompt or the transcript's last row off
screen, and it is virtual: only the agents on screen are read.

Keys:

- `down` on the prompt's last line moves into the list, at `main`.
  While `up`/`down` are recalling history, `down` first walks forward
  to your draft, and only then into the list; `up` on an empty prompt
  still takes back the last queued message, and an open command
  palette keeps `up`/`down` for itself.
- In the list, `up`/`down` (and `pgup pgdn home end`) move, skipping
  swarm labels; `up` past `main` returns to the prompt.
- `enter` opens the selected thread: `main` shows the conversation, an
  agent opens its live focus view (`/agents <id>`), a command opens or
  closes the last `ui.dock.tail_rows` lines of its output under it.
- `ctrl+o` on a command opens or folds its call's output in the
  transcript, when the call shows there; a step agent's command opens
  its tail as `enter` does.
- `esc` returns to the prompt. Typing, or any editing key, returns to
  the prompt and does what it does there, so nothing typed is lost.
- `ctrl+k` on a running command asks, and a second `ctrl+k` stops it.

`/kill` stops a command the same way from the prompt: `/kill` picks
from the running ones, `/kill <id>` names one, and both ask first.
Only commands our agents started can be stopped.
