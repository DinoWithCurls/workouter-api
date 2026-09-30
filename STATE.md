# Where this is, as of 2026-09-30, end of day (eighth session)

*Rewrite this file at the end of every session. It is the thing a new session reads to
find out what is true right now, and a stale one is worse than none.*

## The goal, before anything else

**An agent that plans his training.** A model with **tools over this Postgres store** decides
each day; code supplies the tools, the loop and the guardrails. Ruled by him 2026-09-28
(`../AGENTS.md`). **Tokens are the budget, time is not.** Design: `docs/agent-design.md`.

## 2026-09-30, afternoon: a complete week at 8.8k a day (B24 done)

`fc01ccb`, `a23c7c7`, and the L4 commit. One warning round a day (a refusal carries it); a smaller first
message; the week so far as lines plus "Loads fixed by earlier days"; the anchor, "may not copy" and
the first assist stated as lines, from `validate.OpenWith` / `validate.FirstAssist`. Week 7 first
requests **4,778-5,251** (were 5,729-6,136). Week 5 backtest: **6 of 6 days, clean, 52.8k, 8.8k a day**
(was 4 days at 12.1k). **Failed tool calls (`tool_use_failed`) are charged by Groq** and now by the
agent too; the L3 run's 53.6k was really ~66k. ~173k Groq spent today. Numbers: `../PLANS.md` §1.

**Quality is the gap now:** loads his way 27% (4/15) against 34% for repeating last week. The agent
held where he went up, in every run. Cause found the same day: rule 3 stepped only on reps *over* the
target (his weeks 1-6 did that once) and the history never showed the target. Rule 3 is now "top of
the range" (his ruling, `8cf55ea`) and the target is on each latest exposure (`777aae5`). Not yet run.

## 2026-09-30: week 7, by hand, and one validator fix

No agent run and no Groq spend in the morning. Week 7 was planned by hand from the week 6 log
(`../plans and logs/week-7-plan.json`), after talking the log over with him first. He wants the agent
to work that way in **v1.1** (TRACKER B25). The plan passes `validate` with 0 errors.

- **Week 6's log is in the DB** (`weeks`, source `migrated`), inserted alone: `dbseed` would
  also have stored the hand-made week 7 plan as history, so don't re-seed while that file sits in
  `plans and logs/` unless the plan is meant to be in there.
- **Migration 0010, `week_digests.incomplete`**: "couldn't complete" used to be lost at ingest,
  so a failed movement read as "no pain, not hard" and the reduction check refused a correct
  rung down (week 7 hammer curl). It now justifies a reduction, and the agent's history line
  shows it. `52f1775`, pushed.
- **Knee/achilles issue: `light` → `hold`** (his ruling). Profile file, live skill, DB
  (`person`, old version in `person_history`) and claude.ai all carry it. Calibration is now
  **27/27**: the two week 2 pins for the lost outcome and two week 6 leg press pins went.

## The backend is closed up to EC2

**What runs** (all built 2026-09-29, all tested):

- **The agent** (`internal/agent`, `cmd/agent`): one conversation per day. The rules are the
  system prompt (1,568 tokens); the day's facts are the first message (person, constraints,
  out-for-pain, candidates, ladders, three exposures of each, the week so far, what opened the
  day type lately, never-trained candidates, sets per muscle). Tools: `get_history`,
  `submit_day` (enums are the day's candidates, read from the DB every run). The validator is
  the gate; **warnings go back once** (anchor, variety, novelty); refusals name what passes.
  Guards: token cap (`agent.ErrCap`), same refusal twice stops, turn cap, `tool_use_failed`
  retried.
- **The API** (`internal/api`, `cmd/server`, `docs/api.md`): library, weeks, plan/log get, log
  `PUT` (archives the one it replaces, rebuilds digests), profile get/`PUT` (versioned),
  **async per-day generation** with jobs that survive restarts. Bearer token; loopback only
  without one. JSON logs. His real weeks are backtest-only.
- **The image** (`Dockerfile`): 51 MB, server + `dbmigrate`, run against a scratch database.
- **Migrations 0008-0009**: jobs, generated_days, week_history, person.source + history.
- **Removed**: the one-shot planner and the notes agent (git keeps them).

**Measured today** (Groq, week 5 Push/Pull/Legs): a clean day is **one turn, ~5.5k**; a day
with one repair or warning ~10-11k. Local token estimates match Groq within ~30. The first
backtest of a partial week kept **18%** of his real movements and moved **67%** of loads his
way (repeat-last-week: 94% / 34%), which is what the novelty warning is for. Full-week result
below.

**Full-week backtest, week 5** (`runs/20260929-134103-eval-w5-report.json`, with the novelty
check): **4 of 6 days in 54.4k**, then the 60k cap. Kept **33%** of his movements (up from
18%), **55%** of loads moved his way (baseline 34%). It holds where he went up (chest press,
cable row, leg curl) and raised leg press where he held. **Cost is the problem now: 13.6k a
day**, because most days took 2-3 turns (each extra turn re-sends ~5k). The next lever is fewer
refusals and warnings per day, not a smaller prompt. Groq spent 2026-09-29: ~170k of 200k.

## When work resumes: check first (free, about 2 minutes)

```sh
git status -sb                      # on task/context-builder?
docker compose up -d                # OrbStack must be running
go test ./...
go run ./cmd/budget                 # every day's first request fits; exits 1 if not
go run ./cmd/validate -all          # "27 errors found, 27 pinned, 0 new, 0 gone"
go run ./cmd/agent -week 7 -days 1 -dry
```

A scratch database for end-to-end runs (never touches his data):
`docker compose exec -T db psql -U admin -d workouter -c 'CREATE DATABASE workouter_e2e'`,
then `DATABASE_URL=<…/workouter_e2e…> go run ./cmd/dbmigrate && … dbseed && … dbingest`.

## Next, in order

0. **`go run ./cmd/eval -week 5 -n 1 -cap 60000`** (~55k Groq): the first run under the new rule 3
   (step at the top of the rep range, his ruling 2026-09-30) and with the target on each history line.
   If loads move his way clearly above 34%, apply the same rule 3 to `../skill-v2/SKILL.md` (back it up
   first) and the live copy. Then the cleanup for going public (C1): `../PLANS.md`. API hardening (B26)
   goes with EC2.
1. **EC2, Postgres on AWS, backups (A8).** Decide RDS vs Postgres on the instance; nightly
   `pg_dump` to S3 before his history lives only there; restore from the local DB.
2. **The app (A2 + A4)**: design update with per-day generation, log sync by `PUT`, library
   refresh, profile page (A3), data-loss bugs (A1). The contract is `docs/api.md`.
3. **Agent quality** (continuing): movement choice against his real weeks (`cmd/eval`); keep the
   day's facts small enough that a repair turn keeps room for the reply (`cmd/budget`: worst
   case leaves ~2.1k).
4. **Library (B22)**: mat/mobility rows with a `mat` implement; grips on upright row and
   incline curl.
5. **Multi-user (B6)** only when a second user exists: token → user, `user_id` on the tables.

## Waiting on him

- **B14:** the assist stack's real values and top. (B16, the old claude.ai skill, is done.)

## The commands

```sh
go run ./cmd/server                                # API on 127.0.0.1:8080
go run ./cmd/agent -week 7 -days 1,4 -cap 22000    # spends; one conversation per day
go run ./cmd/eval -week 5 -n 1 -cap 60000          # spends; plans week 5, scores it vs the real one
go run ./cmd/eval -week 5 runs/<agent run>.json    # scores a run on disk; spends nothing
go run ./cmd/budget
go run ./cmd/validate -all
```

From clean: `docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest`.
A movement added to `../skill-v2/references/movement-library.json` (implements in
`gym-profile.json`, diagram in the app) lands with `go run ./cmd/dbseed`; seeding only appends.
