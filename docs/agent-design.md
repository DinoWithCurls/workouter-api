# The agent

**Status, 2026-09-29:** built, running per day (`internal/agent`, `cmd/agent`) and behind the
API (`internal/api`, `docs/api.md`); measurements in `STATE.md`. This file replaces `generation-design.md` and the four documents
before it, which designed a one-shot prompt with no tools. They are in git history.

**Changed from the first cut, by measurement (2026-09-29):**
- **The day's facts are pre-loaded** in the first message, not fetched by `get_day_context`.
  Every day needs all of them, so the fetch turn cost ~2.3k a day and bought nothing. Ruled
  by him. A clean day is one turn, ~5.4k.
- **One conversation per day**, not per day type. With the facts pre-loaded, a second day in
  the same conversation re-sends everything anyway, so it saves nothing.
- **No `check_day`.** `submit_day` returns the same findings; a separate check is a turn.
- **Warnings go back in one round per day**, on the first submission that trips any, refused or
  not (an accepted day 4 copied day 1 because the variety warning never reached the model; a
  refusal that hid the anchor warning cost week 5 day 3 a turn). After that round every warning
  passes silently, so an unchanged resubmit keeps the day. Once per check was tried and cost
  week 5 day 5 a second round (2026-09-30).
- **Guards:** a per-run token cap checked before every send; stop when the same slots fail the
  same checks twice; a 400 `tool_use_failed` counts as a turn and is retried.
- **Warnings it hears once:** the anchor (a day type's opener held under three weeks), a day
  that copies another, and a fourth never-done movement in a week.
- **Tool results are facts, never verdicts.** "Never trained (welcome for variety)" produced a
  day of five new movements; the line now says only which are new and how many the week uses.

## What it is

A model, separate from Claude, with **tools over the Postgres store**, that plans next week.
In his words: *"The agent would plan the stuff, not the code."* He asks for a plan and it is
ready later; slow is fine, **wasted tokens are not**.

## Who decides what

| the agent decides | code does |
|---|---|
| which movements fill each day, and their order | serves data through tools |
| sets and rep targets | checks invariants and refuses a plan that breaks one: a load on a real rung, at most one step up, injury limits, excluded movements, the shape of the week |
| every load: up, hold or down | fills a field only when it has exactly one legal value |
| what a note in the history means (pain, "keep it the same") | stores the plan, logs every call, measures |

**The one rule this file exists to hold:** when the agent gets something wrong, the answer is
a better tool, a better tool result, a check whose message names what would pass, or an eval
that shows the mistake. **It is never moving that judgment into code.** Planning in code was
proposed on 2026-09-28 and is ruled out.

## The loop

- **System prompt:** `RULES_OF_CREATION.md`, sent whole (rules are never fetched), the tool
  definitions, and the task. Its opening still says "there is nothing else to fetch"; that is
  rewritten for tool use in the spike.
- **One short conversation per day type** (push, pull, legs). Days already decided are stored
  server-side and read through a tool, not carried in the conversation.
- **Go runs the tool calls one at a time** (Groq does not support parallel tool calls on this
  model), appends each result, and stops when a submit is accepted or a cap is hit.
- **Caps, asserted like the old block ceilings:** turns per session, tokens per request (the
  gate is prompt + reserved output, 8,000, checked before the model runs), tokens per session.

## Tools, first cut (the spike tests these)

| tool | returns |
|---|---|
| `get_day_context(day_type)` | everything one day type needs, in one result: candidate movements (excluded ones removed), their implements, their recent sessions, the ladders for those implements, the limits (issues and holds in force that week) that touch them, and the days already decided this week, as compact lines |
| `get_history(movement_id, weeks)` | deeper history for one movement, when the recent sessions are not enough |
| `check_day(day)` | the validator's findings, each naming what would pass |
| `submit_day(day)` | stores the day if it passes every check; otherwise the findings |

Tool schemas enumerate movement IDs and implements: a 586-token probe on 2026-09-28 asked for
`"lat pulldown"` instead of `lat_pulldown`, and prescribed 37.5kg on a pin stack that moves in
5kg steps.

## Tokens

Measured on his free key, 2026-09-28: **caching saves nothing.** An identical 4.8k prompt sent
two seconds later was refused at admission ("Used 4468, Requested 4839"), and a warm repeat a
minute later reported no cached tokens and cost the full 4.8k. Every token the loop re-sends is
paid for, so:

- few turns: coarse tools, a clean day type in two turns (fetch, submit). Every extra tool
  call is another full re-send, which is why the limits and the decided days ride in
  `get_day_context` instead of having tools of their own;
- small results: compact lines, no pretty JSON, only the movements in play;
- short conversations: one per day type, state in the database;
- `reasoning_effort: low`, and the caps above.

**The number that judges every change is tokens per clean week**, reported by `cmd/eval`.

**Estimate, to be replaced by the spike's measurement:** turn 1 re-sends rules (1,524),
tool definitions (~600) and the task, ~2.4k; turn 2 adds the day context (~2k, from today's
measured blocks), ~4.6k, and returns the day (~1.3k with reasoning). About 8-9k per clean day
type, **25-30k per clean week**, and each fix after a refused submit costs roughly another 6-7k.
That is the same range as the one-shot's measured 24-36k, not below a clean one-shot (~18k).
The agent is not automatically cheaper; it gets cheaper by being refused less (enums, checks
that name what passes) and by smaller results. Production is one week a week: ~15% of a free
day. Development is where tokens go: an eval of three weeks is ~75-90k.
Free tier: 30 RPM, 8,000 TPM, 1,000 RPD, 200,000 TPD.

## What it has to beat (the retired one-shot design, measured 2026-09-28)

24-36k tokens per week; 2 of 6 eval runs gave a clean week; 42% of tokens went to repairs;
runs on identical input shared 56-64% of their movements.

## What carries over

The store and ingest (what the tools read); `internal/validate` and its 31 calibration pins
(`check_day`, and the gate on `submit_day`); `internal/tokens` (per-turn budgets); the
renderers in `internal/prompt` (tool output); `cmd/eval` (measuring the agent against his weeks
and the repeat-last-week baseline); the Groq client and its retries. Retired: the pairs
builder, the worst-case preflight, the one-shot repair loop.

## Open

- whether the planning agent writes the notes when it submits, or a second call does;
- one session per day type, or one for the whole week: measure both;
- how long a tool result may be before it costs more turns than it saves.
