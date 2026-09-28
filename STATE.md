# Where this is, as of 2026-09-28 (sixth session, before a pause)

*Rewrite this file at the end of every session. It is the thing a new session reads to
find out what is true right now, and a stale one is worse than none.*

**Work may pause for a while after this session.** Everything needed to resume is on this
page and in `../TRACKER.md`. Don't trust any number here without re-running its command.

## In one line

**Generation now has a measuring stick; nothing has been measured with it yet.** `cmd/eval`
scores repeated runs against each other and backtests them against the real week, beside a
"repeat last week unchanged" baseline. No week the model has written is one he would train,
and the two identical-input runs of 09-16 share only 42% of their movements.

## What changed on 2026-09-28

- **`cmd/eval` + `internal/eval`** (B17, 5 tests). Scores N generated runs, or files already
  on disk for free. Reports repeatability (clean runs, movements shared per day, same load
  where both runs chose a movement) and, when the store has the real week, a backtest (his
  movements kept, same load, same direction up/hold/down) with the baseline. Baselines:
  weeks 4/5/6 = 35% / 34% / 67% same direction.
- **`generate` records the prompt it sent** (`Call.Sent`) and takes temperature and seed
  (`groq.Chat.Seed`). The 429 retry moved to `groq.Retrying`, pacing to `generate.Pace`.
- **Rules written for any person.** `RULES_OF_CREATION.md` has no he/him/his; the model-facing
  strings in `validate.go` (first-load) and `person.go` (holds heading) are neutral too.
  Budget exits 0 (rules 1,524 of 1,600), calibration 31/31.
- **Ruled by him:** a `users` table replaces `personID = "default"`; the profile becomes
  real columns there, edited from an app screen, and versioned because weight and issues
  change (B6, B7).
- **Portfolio:** `../portfolio/` (detailed write-up, 4-minute story, interview Q&A, things to
  do better) and the interactive explainer https://claude.ai/artifact/6fFgSXHVYnFBv4ehi9EL3w.

Committed on `task/context-builder` on 2026-09-28, not pushed. `TRACKER.md` and
`portfolio/` sit outside both repos, unversioned.

## When work resumes: check first (free, about 2 minutes)

```sh
git status -sb                      # on task/context-builder? anything uncommitted?
docker compose up -d                # OrbStack must be running
go test ./...
go run ./cmd/budget                 # exits 0 if every pair fits
go run ./cmd/validate -all          # "31 errors found, 31 pinned, 0 new, 0 gone"
```

If week 6's log or week 7's plan now exists in `../plans and logs/`, re-seed first:
`go run ./cmd/dbseed && go run ./cmd/dbingest`. **Don't ask him for the log; he asked not
to be chased.**

## The plan, in order

Each step says what it costs. Groq's free tier allows 200k tokens a day; a generated week
is about 19–41k.

1. **First real eval (B17 → B13).** `go run ./cmd/eval -week 5 -n 3`: about 57–123k tokens,
   ~12 minutes. That's a backtest against real week 5 and a repeatability reading in one run.
   Name the spend to him first. This is the baseline every later change is judged against.
2. **Repeatability (B13), one lever at a time, each followed by the same eval:**
   1. `-temperature 0.3 -seed 7`: no code, one eval.
   2. Strict `json_schema` output with an enum of movement IDs: small code, removes shape
      errors.
   3. **Loads in code**: a progression function (reps against target, difficulty, pain flag,
      the ladder) proposes up/hold/down, and the model receives it as a fact. The biggest
      lever: the playground estimated it halves a week's tokens and removes 4 of 9 wrong
      answers. Design it before building; it touches `RULES_OF_CREATION.md` §Progression.
3. **Agent 2, the notes (B5).** Milestone 1 can't be judged without it.
4. **Users and the profile (B6, B7).** No model spend; can go in parallel with 2–3. Design
   to confirm with him before migrating:
   - `users`: id, plus the stable profile fields as columns (goals, schedule, availability)
   - time-varying facts as dated rows, which is the versioning he asked for: bodyweight
     measurements; issues (opened week, cleared week, handling, clears-when); holds (from
     and to week); exclusions
   - `user_id` on `weeks` and `week_digests`; `personID` from the request
   - the app screen reads and writes it (A3)

   Dated rows also fix the backtest leak: today the person block is the profile as it is
   now, so a week-5 backtest sees later issues. **`user-profile.json` is his medical data:
   ask before migrating it.**
5. **Generate endpoint (B8)** on `prompt.Context`, user-keyed. **Run the API locally and
   test it end to end** before anything is deployed.
6. **Before the repo goes on a CV:** rewrite `README.md` (it describes deleted routes), fix
   the `dropped` legend (B10).
7. **Then deploy: EC2, logging, backups** (A8). The database will hold the only copy of his
   history, so backups come with the deploy, not after it.
8. **Then the app (his order, 2026-09-28):** a design update (A2), with the data-loss bugs
   (A1) fixed along the way, not ahead of it. Keep A1 item 2 in view: a note typed before
   the phone locks is lost, because it saves only on blur. Then the profile screen (A3) and
   the Generate button (A4).

## Waiting on him

- **B14:** the assist stack's real values and top weight.
- **B16:** delete or replace the old workout skill on claude.ai.
- The spend for step 1.

## The commands

```sh
go run ./cmd/budget                              # every pair asserted; exits 1 if one is over
go run ./cmd/validate -all                       # calibration against the 31 pins
go run ./cmd/eval -week 7 runs/*-w7-plan.json    # score files on disk; spends nothing
go run ./cmd/eval -week 5 -n 3 -dry              # what a real eval costs
go run ./cmd/eval -week 5 -n 3                   # generate 3 and score them (spends)
go run ./cmd/generate                            # write week N+1 for real (spends)
```

From clean (the database is disposable; everything re-derives from the files):

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest
```

## What is not yet true

- No generated week is trainable. The latest complete one (`runs/20260916-135001-*`) has 5
  errors under today's checks.
- Agent 2 doesn't exist; generated weeks have no notes.
- No HTTP endpoint; `cmd/server` was deleted 2026-09-16.
- One person only; the profile is a file with no schema.
- `performedOrder` reaches no prompt (B11). The `rules` table is unused.
