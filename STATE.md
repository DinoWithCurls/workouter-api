# Where this is, as of 2026-09-16 (end of fifth session)

*Rewrite this file at the end of every session. It is the thing a new session
reads to find out what is true right now, and a stale one is worse than none.*

**Check the branch first: `git status -sb`.** The work is on `task/context-builder`.
`main` is still the 2026-09-04 commit, and its STATE.md says nothing has ever run. On
2026-09-07 an end-of-session push left the checkout on `main` for a week.

## In one line

**The day's shape, and it repeated four times: a week passes every check there is, and then
the check that was missing shows what it was hiding.** Week 7 was generated clean at 11:25,
scored 28 errors by 13:00, regenerated clean at 13:50, and scores 5 against the two checks
added at 15:00. That is not thrash — each round caught something real — but a clean run
means "nothing we have thought to check", never "safe".

**What the validator now enforces**, all added 2026-09-16 and all tested:

| check | what it refuses |
|---|---|
| `constraint` | a movement an open issue or a hold covers, at `block` / `light` / `hold` |
| `step-size` | an increase over 10% of the load carried |
| `reduction` | a load going DOWN with no constraint, no pain and no "hard" behind it |
| `first-load` | a first prescription at the hard end of a counterweighted machine |
| `mid-week-rise` | a load rising between two days of one week |
| `held-not-dropped` | (warn) a hold carried out by deleting the movement |

**Constraints are resolved to movements server-side.** Joint-load labels on 40 of 72
movements, three levels he ruled (`block` only on his word), and a `holds` entry he can
set. His live hold is `hold-all-2026-09-16`, scope everything, level hold.

**Progression has a step size, and an A/B decided it before the rules moved.** Two readers,
identical data, only the Progression section differing: 1 of 33 loads outside the cap
against 11, 3 validator errors against 13. In `RULES_OF_CREATION.md` and — he lifted the
standing rule against editing it — in `skill-v2/SKILL.md` and the installed skill.

**The repair loop is what makes the checks worth having.** Legs came back with five
knee-loading movements he has never logged; one repair of ~800 tokens fixed it. Every
generated week since this began made that mistake and only a human reading it ever caught
it before.

## First thing to do next session

**Do not ask him for the week 6 log. He is still training it** — sick, running long, first
PPL done and deliberately not shared. He asked not to be chased about it. Until it lands
the store's last-carried loads are week 5's, which is correct.

Nothing is blocked on it. Pick up at "What to do, in order" below; his own steer at the end
of this session was **the app's data-loss bugs**, because they can eat logged sets while he
is training right now, and the API is at the point where more work on it is polish.

## The state of each phase

| phase | what it is | state |
|---|---|---|
| 0-4 | measurements, store, ingest, context builder, `RULES_OF_CREATION.md` | done by 2026-09-07 |
| 5 | generate a week | generator built 2026-09-15; **first clean whole week 2026-09-16**, then shown unsafe by the checks added the same day. Agent 2 (prose) not built. No endpoint, no app button |
| 6 | validator | constraints, step dating, mid-week rises, held-not-dropped added 2026-09-16. **Calibration is no longer "weeks 4-6 clean"** — weeks 4 and 5 raise leg press mid-week and week 6 works a knee issue, and he has ruled those his own mistakes. The baseline is weeks he would repeat |

## The commands

```sh
go run ./cmd/budget                 # week N+1's three pair requests, asserted; exits 1 if one is over
go run ./cmd/budget -unit week      # the retired whole-week request, over its ceiling at ~5,600
go run ./cmd/generate               # write week N+1 for real; exits 1 unless zero validator errors
go run ./cmd/validate -all          # calibration; weeks 4-6 must pass clean, week 3 fails once
go run ./cmd/validate -file runs/<ts>-generate-w7-plan.json -week 7
```

Pair budget at session end: **4,199 / 4,334 / 3,965** content, leaving **3,727 / 3,592 /
3,961** for the completion; no pair has used more than ~1,650. Every command prints its own
numbers — run it rather than quoting these.

From clean (the database is disposable; everything in it re-derives from the files):

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest
```

## What changed on 2026-09-15

Argued in full in `../workouter/docs/decisions.md`, three entries dated today. Open items in
`../workouter/review_doc.md`, *Open 2026-09-15*.

- **A code review of both repos** found the validator trusting what the model named (an
  unknown implement switched the rung check off; a wrong one passed any load on its ladder),
  rule 4 reading the week the reply claimed, day numbering the app refuses passing, a null
  load refused on bodyweight options, per-set rep schemes passing. The task's output example
  was his real week 6 day 1 slot. History never said what a load was lifted on (`0005`). All
  fixed and tested; each was reproduced first.
- **His rulings:** weeks 1-3 may be janky and the code follows the current library; the return
  rule for exercises taken out for pain; pairs as the unit; zero validator errors required.
- **Built:** `prompt.Context` (one store read per week → the pair requests and the validator's
  facts, shared with `cmd/validate`); `internal/generate` (code fills single-implement
  movements, `validate.Days` per pair, up to two repairs, cut-off replies asked again);
  `cmd/generate` (writes the week to `runs/` in the app's Plan schema — rest times from his
  own plans, a sentence on a returning exercise; generated plans parse through the app's zod
  schema); the OUT FOR PAIN list in the task.
- **The database was rebuilt from clean.** It had been migrated from a draft of `0001_init.sql`
  edited after it was applied, so `dbmigrate` refused all new migrations. `0005` applied since.

**Real calls, for the record:** `runs/20260915-191016-unitprobe-*` (week 0/3, pairs 6/6, days
6/6 — the probe's code was a scratchpad experiment and is not in the repo) and
`runs/20260915-2035*`, `-2037*`, `-2039*-generate-w7-*` (the three generated weeks). About 175k
of the 200k free daily tokens were spent on 2026-09-15.

## What is not yet true

- **Agent 2 does not exist.** Every generated week has an empty `coachNotes` and 33 empty
  `notes`; his own week 6 carries an explanation on all 33 slots. **This is what blocks
  milestone 1**, not the decisions — the question is whether the model writes a week as good
  as his, and his includes the prose. The comparison cannot be run against a week with the
  explanations stripped out.
- **There is no endpoint and no button.** `cmd/server` was DELETED on 2026-09-16: its
  `/v1/generate` was live and wired to the retired builder — no budget, no validator, no
  constraints, no holds — so a button pointed at it would have shipped an unsafe week. The
  replacement is built on `prompt.Context` when the button is.
- **The latest generated week has 5 errors** (`runs/20260916-135001-generate-w7-plan.json`):
  four `reduction` and one `first-load`, both checks written after it was generated. It has
  not been regenerated; that costs ~24k tokens and he wants the spend named first.
- **"Is the week GOOD?" is unbuilt and unanswerable today.** Nothing measures quality, and
  `weeks`' key `(week, kind)` cannot hold a generated plan beside a real one. Deferred on
  purpose: changing a primary key to enable a comparison that needs agent 2 first is work in
  the wrong order.
- **`SKILL.md` still does not carry the return rule** (`review_doc.md` item 11). It was
  blocked on it being his file to edit; **he lifted that on 2026-09-16**, so it is now just a
  paste nobody has done.
- **`performedOrder` still reaches no prompt.**
- **The app loses logged data in two ways** — *Open 2026-09-15* items 1 and 2 — and can log a
  weight the rack does not have (item 3). **His steer at the end of this session: do these
  first.** He is training week 6 right now, importing and logging, and this is the only thing
  on any list that can destroy his data today.
- **`design-language.md` is not written.** His stated part 2 for the 2026-09-16 session,
  never reached. Still owed before any other app work — except the data-loss bugs, which he
  moved ahead of it.
- **The emulator is not installed.** Android SDK is set up; he will re-add it.

## Decisions owed by him

1. **Are Smith squats and loaded calf raises `block` rather than `light`?** He named both as
   the things that could bring the knee and achilles back, and the latest generated week puts
   a Smith squat and TWO calf raises in day 6 — all lighter than he last carried, so `light`
   is satisfied and the checks pass them. Standing and seated calf raises are different
   muscles (gastrocnemius vs soleus) but one shared achilles tendon, so it is dose, not
   redundancy. His call; the levels are one word each in his profile.
2. **Where his profile lives, and whether it goes into a repo.** Two hand-kept copies, no
   sync, no version control, one live medical report. See `decisions.md` 2026-09-16.

*Closed 2026-09-16:* joint-load facts — ruled (`light` by default, `block` only on his word)
and built.

**Ruled at session end, 2026-09-15** (recorded in `decisions.md`):

- **The app starts with its UI design language, before anything else**, then the two
  data-loss bugs. No document for the update exists — neither the files nor past session
  transcripts have one. The brief is `AGENTS.md` *How we work*: design is not settled, bring
  real opinions (motion, hierarchy, what stops it looking generated), do not ask him to
  specify. The current language is **Rack × Rung** (`workouter/README.md` *Design*,
  `RELEASES.md` 2026-07-26); the retired *Tide* plan is in git at
  `fe4303c^:docs/ui-redesign-plan.md`. Write the proposal as `workouter/docs/design-language.md`
  for him to react to, then build.
- **How the phone reaches the API:** the app runs on the **Android emulator** against the
  local API first; once the app is fine the backend is **deployed to AWS EC2**; the emulator is
  tested against that URL; only then is the app updated on the phone. Known before starting:
  the Android SDK is set up but the emulator is **not installed** — he deleted it a few days
  before 2026-09-15 and will re-add it (`~/Library/Android/sdk` has platform-tools and
  platforms, no emulator or system image); the emulator reaches the
  Mac's localhost at `10.0.2.2`; Android refuses cleartext `http` by default, so a dev build
  must allow it; where Postgres lives on AWS and how it is backed up is open (2026-09-04 leaned
  toward managed Postgres beside the binary, because the database will hold the only copy of
  his history).

## What to do, in order

**Reordered by him at the end of 2026-09-16.** The API was made solid first, as he asked;
the design language then lost its place to the data-loss bugs, because he is training and
logging right now and those bugs can destroy what he logs.

1. **The app's data-loss bugs** — `review_doc.md` items 1, 2 and 3. Re-importing a week can
   delete logged sets while the screen says they are kept; a note is only saved on blur, so
   locking the phone loses it; a weight the rack does not have can still be logged.
2. **`design-language.md`** — the proposal, written for him to react to, before any other app
   work. Untouched so far. The brief is `AGENTS.md` *How we work*: bring real opinions on
   motion and hierarchy, do not ask him to specify.
3. **Cheap API leftovers**, any time: paste the return rule into `SKILL.md` (item 11, now
   unblocked); fix the history legend's description of `dropped` (item 5); regenerate week 7
   against the two newest checks (~24k tokens, name the spend first).
4. **Agent 2.** The prose pass. This is what milestone 1 is actually waiting on — a week with
   no notes cannot be compared against his, which carry one on every slot. Open question
   worth measuring rather than arguing: whether it needs its own call at all, or whether
   agent 1 has the completion room to emit notes alongside the numbers. It has never used
   more than ~1,900 of ~3,300.
5. **Add or swap an exercise** (shape ruled 2026-08-06) and **the constraints screen** — the
   one that shows what is holding his loads and what is out for pain. `clearsWhen` and his
   `holds` entry exist in the data and nothing surfaces them.
6. **The Generate Plan endpoint and button**, on `prompt.Context`: emulator against the local
   API, then EC2, then the emulator against EC2, then the phone. The button stays last, so an
   unsafe week is never one tap away.

## Version control

`task/context-builder` carries seven commits from 2026-09-15 on top of `cd8972e`, this
file's the last; nothing pushed. `../workouter` docs are on `docs/decisions-and-milestone-1`, not pushed. He
authorized commits on 2026-09-15 when verified; confirm again in a new session. No
`Co-Authored-By` or `Claude-Session` trailers, ruled 2026-09-07.
