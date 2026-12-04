# 0010 · The model starts swarms with a tool, not a keyword lexicon

- Status: accepted
- Date: 2026-12-04
- Issue: #199
- Supersedes: the intent lexicon listed as shared data in [0009](0009-scripted-code-only-in-mock-mode.md)

## Context

Swarms started only when the router's intent detector scored a prompt
above `swarm.intent_threshold`, a noisy-or over word weights in
`intent.json`. The model itself had `list_agents`, `send_message` and
the report tools, but nothing that created agents. In a live session
with kimi-k2.7-code the prompt "Use an agent swarm in order to understand
what's this repo" scored below the threshold, so no swarm ran; the model
reasoned at length that it could not spawn agents and imitated a swarm
with parallel file reads.

A word list cannot tell when a task pays for other agents: it misses
plain requests like that one and fires on "fix" in a one-line question.
The model reading the task can, if it has a way to act and knows it
has one.

## Decision

- Every prompt goes to the main agent. The intent detector, `intent.json`
  and `swarm.intent_threshold` are removed; the setting is listed in
  `internal/config/removed.json`, so an old settings file or variable
  loads with a warning and is ignored.
- The main agent has two tools, catalogued in `tools.json` and
  registered in `internal/app` like every tool: `swarm` (task, optional
  size) and `agent` (one sub-agent of a category, no
  planning). Both go through `router.Router.Spawn`, which reuses the
  existing path: the backend's planner, the consent card when
  `swarm.ask_first` is set, the verifier suite, the run manager
  (`swarm.max_runs`), the executor with worktrees, the governor, the
  account-wide request gate and the meter. A declined card is a tool
  result, not an error; refusals (nesting, limits, a bad category) are
  tool errors.
- The main agent's runs go on beside the conversation (amended by
  #214): the tool returns once the run starts, with its id, label, plan
  shape and a note, and the turn may end, so the user keeps talking to
  the agent while it runs. The `background` argument is gone: every
  main-agent run is in the background. When the run ends the router
  holds its report (compact JSON, as before) and, at the main agent's
  next turn, shows its outcome, offers its branch (the card from #210)
  and posts the report to the mailbox. With `swarm.wake_on_report` an
  idle shell starts that turn at once; a busy one starts it when the
  turn ends. A step agent's runs still return their report when they
  end, and `ctrl+g` still sends a followed run to the background.
- `wait_run` (run id or label, optional seconds, capped by
  `swarm.wait_timeout`) waits for a run on purpose and returns its
  report, which is then not delivered again. When the user submits a
  message meanwhile, the wait ends with a note ("user spoke; run still
  going"), the turn ends and the message is answered next.
- The runtime manual tells an agent that has these tools what they do,
  when they pay off, the limits from the config and that the work lands
  on a branch for review. It never tells the model it cannot spawn.
- Step agents get the tools only while `swarm.nesting` (default 0)
  allows their depth; the router tracks each run's depth and refuses
  deeper calls.
- The consent types move to `swarm/consent`; the mock gets a `swarm`
  scene so a swarm can be demoed without a key.

## Consequences

- Swarms start when the model judges they help, in any wording and
  language, and never because a prompt happened to contain "refactor".
- Starting a swarm costs the main agent a tool round trip, and the
  manual's spawn section costs tokens on every turn; it is kept short.
- A model that never calls the tool never swarms. The live test
  (`TestLiveModelChoosesASwarm`) checks a real model does on the prompt
  that failed.
- The swarm's result reaches the model, so it can sum it up, follow up
  on failed steps, or start another run.
