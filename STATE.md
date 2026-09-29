# Where this is, as of 2026-09-29, end of day (seventh session)

*Rewrite this file at the end of every session. It is the thing a new session reads to
find out what is true right now, and a stale one is worse than none.*

## The goal, before anything else

**An agent that plans his training.** A model with **tools over this Postgres store** decides
each day; code supplies the tools, the loop and the guardrails. Ruled by him 2026-09-28
(`../AGENTS.md`). **Tokens are the budget, time is not.** Design: `docs/agent-design.md`.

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
go run ./cmd/validate -all          # "31 errors found, 31 pinned, 0 new, 0 gone"
go run ./cmd/agent -week 7 -days 1 -dry
```

A scratch database for end-to-end runs (never touches his data):
`docker compose exec -T db psql -U admin -d workouter -c 'CREATE DATABASE workouter_e2e'`,
then `DATABASE_URL=<…/workouter_e2e…> go run ./cmd/dbmigrate && … dbseed && … dbingest`.

## Next, in order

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

- **B14:** the assist stack's real values and top. **B16:** the old workout skill on claude.ai.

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
