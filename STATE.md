# Where this is, as of 2026-09-28 (sixth session)

*Rewrite this file at the end of every session. It is the thing a new session reads to
find out what is true right now, and a stale one is worse than none.*

## The goal, before anything else

**An agent that plans his week.** A model with **tools over this Postgres store** fetches
what it needs and decides the week; code supplies the tools, the loop and the guardrails.
Ruled by him 2026-09-28 in his words (`../AGENTS.md`, top; `../workouter/docs/decisions.md`,
2026-09-28). For four weeks the sessions built a one-shot stuffed prompt instead, under a
09-02 "no tools" ruling that had already been refuted twice, and on 09-28 one proposed a
rules engine in code. **Neither is the goal.**

**Tokens are the budget, time is not.** Slow under 8,000 TPM is fine; wasted tokens are not.
Measured 2026-09-28 on his free key: tool calls work (one at a time); **cached tokens save
nothing on the free tier** (an identical 4.8k prompt 2s later was refused at admission; a warm
repeat reported no cached tokens and cost the full 4.8k). Every token a loop re-sends is paid.

**The design is `docs/agent-design.md`.** The five one-shot design documents before it were
removed on 2026-09-28 (git history has them).

## What exists, and what it becomes in the agent

| built | today | in the agent |
|---|---|---|
| store: `weeks`, `week_digests`, `movements`, `implements`, load patterns | works | what the tools read |
| `internal/validate` + 31 calibration pins | works, 31/31 | `check_plan` tool and the gate on `submit_plan` |
| `internal/prompt` renderers (library, ladders, history, person as of week) | works | tool output formatters |
| `internal/tokens`, the ledger | works | per-turn budget for the loop |
| `internal/generate` (pairs + repair loop) | works sometimes | replaced by the tool loop |
| `cmd/eval` (repeatability, backtest, baseline) | works | measures the agent; add tokens per clean week |
| agent 2 (`RULES_FOR_NOTES.md`, `cmd/notes`, templates) | built 09-28 | notes likely move into `submit_plan`; checks carry over |

Measured today, one-shot agent 1: 82% of its tokens are prompt, 42% are repairs; 2 of 6
eval runs gave a clean week; identical inputs share 56-64% of movements. Agent 2 passes its
checks but states false things (a pin stack "is the total"). The one-shot design is what is
being replaced; these are the numbers the agent has to beat.

## When work resumes: check first (free, about 2 minutes)

```sh
git status -sb                      # on task/context-builder?
docker compose up -d                # OrbStack must be running
go test ./...
go run ./cmd/budget                 # exits 0 if every request fits
go run ./cmd/validate -all          # "31 errors found, 31 pinned, 0 new, 0 gone"
```

## The plan, in order (his order: backend, then local API, then EC2 + logging, then app)

1. **Agent spike (B21).** A Go tool-calling loop on one day type (Push, week 5): tools
   `get_day_context(day_type)` (candidates, their recent history, ladders, the limits that
   touch them, days already decided: one compact result) and `submit_day(exercises)`
   (validated; refused with findings that name what passes). The Groq client needs `tools`
   on the request and `tool_calls` / `role: tool` messages; `RULES_OF_CREATION.md`'s opener
   ("nothing else to fetch") is rewritten for tool use. Measure turns, tokens per turn, tokens per
   clean day, and whether it calls tools sensibly. **Design for few turns:** coarse tools,
   compact line-format results, one fresh short conversation per day type, decided days kept
   server-side and summarised by a tool, not carried in the conversation. About 10-20k tokens.
   Seen in a 586-token probe: the model asked for "lat pulldown" (not `lat_pulldown`) and
   prescribed 37.5kg on a 5kg pin stack, so tool schemas enumerate IDs and submit validates.
2. **The whole week as an agent**, then `cmd/eval` on it against the one-shot numbers above,
   with tokens per clean week as a first-class metric.
3. **Users and profile (B6, B7):** a `users` table with the profile as columns, time-varying
   facts (bodyweight, issues, holds) as dated rows; `personID` from the request. Ask before
   migrating `user-profile.json` (medical data).
4. **Generate endpoint (B8)**, async: a request starts a job, the loop runs, the app fetches
   the plan. Run the API locally and test it end to end.
5. **README rewrite (B20)** before the repo goes on a CV.
6. **EC2, logging, backups (A8).**
7. **The app:** design update with the data-loss bugs (A1) fixed along the way; keep A1
   item 2 in view (a note typed before the phone locks is lost).

## Waiting on him

- **B14:** the assist stack's real values and top.
- **B16:** delete or replace the old workout skill on claude.ai.

## The commands

```sh
go run ./cmd/budget                              # every request asserted; exits 1 if one is over
go run ./cmd/validate -all                       # calibration against the 31 pins
go run ./cmd/eval -week 5 -n 3                   # repeatability + backtest vs real week 5 (spends)
go run ./cmd/eval -week 7 runs/*-w7-plan.json    # score files on disk; spends nothing
go run ./cmd/notes -week 6 -decisions "../plans and logs/week-6-plan.json" -runs 2
go run ./cmd/generate -week 5 -decisions <file>  # agent 2 only, on decided days
```

From clean: `docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest`
