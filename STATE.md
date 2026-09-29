# Where this is, as of 2026-09-29 (seventh session)

*Rewrite this file at the end of every session. It is the thing a new session reads to
find out what is true right now, and a stale one is worse than none.*

## The goal, before anything else

**An agent that plans his week.** A model with **tools over this Postgres store** decides
each day; code supplies the tools, the loop and the guardrails. Ruled by him 2026-09-28
(`../AGENTS.md`, top). **Tokens are the budget, time is not.** Design: `docs/agent-design.md`.

## What runs now (built 2026-09-29)

`go run ./cmd/agent -week 5 -days 1,4` plans days, **one conversation per day**:

- **System prompt:** `RULES_OF_CREATION.md`, whole (1,568 tokens). Its opener is rewritten
  for tools.
- **First message:** the day's facts, pre-loaded (ruled by him 2026-09-29: a fetch turn cost
  2.3k a day and bought nothing). Person, constraints, out-for-pain, candidates, ladders, last
  three exposures, the week so far, plus three facts added today: **which movement opened
  this day type in each of the last three weeks** (the anchor), **never-trained candidates and
  how many the week already uses**, and **working sets per muscle group over two weeks**.
- **Tools:** `get_history(movement_id, weeks)` and `submit_day(exercises)`. Movement and
  implement enums are the day's candidates, **read from the DB every run**: a movement added to
  the library reaches the agent with no code change (proved today with three new ones).
- **The gate:** `submit_day` runs `internal/validate` on the day beside the week's decided
  days and returns only this day's findings, each naming what passes. A day that passes with
  **warnings goes back once**; submitting again unchanged keeps it.
- **Guards:** a per-run token cap (`-cap`, default 12k, checked before every send at
  prompt + full reply reserve); stop when the same slots fail the same checks twice; turn cap;
  a 400 `tool_use_failed` is retried as a turn, any other 400 ends the day.
- `-dry` prints the system prompt and each day's first message with token counts, spending
  nothing. `-decided runs/<file>.json` treats that run's accepted days as decided.

**Tests:** `internal/agent` (12 tests, fake model), `internal/groq/tools_test.go` (wire
format), `internal/prompt/agent_test.go` (day facts). Every guard was mutation-checked: each
one, broken on purpose, fails a test.

## Measured 2026-09-29, week 5 Push (61k Groq tokens spent in the day)

| run | day 1 | day 4 |
|---|---|---|
| fetch tool + submit | clean, 2 turns, 7.6k | — |
| pre-loaded, "welcome for variety" wording | 5 new movements; dip at 100kg assist accepted | stuck on an unsatisfiable refusal; stopped by hand (20.8k for the run) |
| pre-loaded, facts only | clean, **1 turn, 5.4k** | clean, 1 turn, 5.5k, but an **exact copy of day 1** (warning never reached the model) |
| + anchor fact, warnings returned | clean, 2 turns (called `get_history` on its own), 10.7k | refused (first dip at 5kg assist), then cut by the cap |

**A clean day is ~5.4k in one turn; a day with one repair ~11k.** Six clean days ~33k a week.
Local token estimates match Groq's `prompt_tokens` within ~30.

**What is still wrong:** the agent **drops the anchor** (`seated_chest_press`, which opened
every push day since week 3) even with the OPENED fact in front of it. The rule is judgement,
so the next fix is a **warning check** ("the anchor of this day type is missing"), which now
reaches the model once. Also owed: a whole-week run and `cmd/eval` on it.

## When work resumes: check first (free, about 2 minutes)

```sh
git status -sb                      # on task/context-builder?
docker compose up -d                # OrbStack must be running
go test ./...
go run ./cmd/budget                 # exits 0 if every request fits
go run ./cmd/validate -all          # "31 errors found, 31 pinned, 0 new, 0 gone"
go run ./cmd/agent -week 5 -days 1 -dry   # the day's first message, 0 tokens
```

## The plan, in order (his order: backend, then local API, then EC2 + logging, then app)

1. **Finish the agent (B21):** anchor warning check; then all six days of week 5, cap ~45k;
   then `cmd/eval` on it against his real week and the repeat-last-week baseline, with
   tokens per clean week reported.
2. **Library additions still owed him:** pulldown attachments as new IDs, once he says which
   his gym has; mat/mobility entries (a `mat` implement, duration not load); diagrams in the
   app for every new ID.
3. **Cleanup pass (his instruction: after the tools work):** retire agent 1
   (`internal/generate` pairs + repair loop, `cmd/generate`) and agent 2 (`cmd/notes`,
   `RULES_FOR_NOTES.md`); whether the planning agent writes a short note at submit is decided
   then, with his blind rating (`runs/20260928-205219-notes-w6-blind.html`) if he wants it.
4. **Users and profile (B6, B7).** Ask before migrating `user-profile.json` (medical data).
5. **Generate endpoint (B8)**, async; run the API locally end to end.
6. **EC2, logging, backups (A8).** Then **the app** (design update, A1 data-loss bugs).

## Waiting on him

- Which pulldown attachments his gym has.
- **B14:** the assist stack's real values and top. **B16:** the old workout skill on claude.ai.

## The commands

```sh
go run ./cmd/agent -week 5 -days 1,4 -cap 22000   # spends; one conversation per day
go run ./cmd/agent -week 5 -days 4 -decided runs/<run>.json -dry
go run ./cmd/budget
go run ./cmd/validate -all
go run ./cmd/eval -week 7 runs/*-w7-plan.json      # scores files on disk; spends nothing
```

From clean: `docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest`.
A movement added to `../skill-v2/references/movement-library.json` (and its implements to
`gym-profile.json`) lands with `go run ./cmd/dbseed`; seeding only appends.
