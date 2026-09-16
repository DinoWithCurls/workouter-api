# Where this is, as of 2026-09-16 (end of fifth session)

*Rewrite this file at the end of every session. It is the thing a new session
reads to find out what is true right now, and a stale one is worse than none.*

**Check the branch first: `git status -sb`.** The work is on `task/context-builder`.
`main` is still the 2026-09-04 commit, and its STATE.md says nothing has ever run. On
2026-09-07 an end-of-session push left the checkout on `main` for a week.

## In one line

**A whole week passed the validator end to end for the first time, and then the checks that
were missing showed it was not safe.** `go run ./cmd/generate` wrote week 7 in three asks,
no repairs, 0 errors, 0 warnings. Read by hand against his open issues it put two new
deep-knee-flexion movements into leg day, raised a calf raise above what he last carried
under an achilles issue, and raised five loads between day 3 and day 6. Under the checks
added since, that same file scores **28 errors**.

**Constraints are now resolved to movements server-side and checked.** Joint-load labels on
40 of 72 movements, three levels (`block` only when he says block, `light`, `hold`), a
`holds` entry he can set, no mid-week rises, and a warning when a hold is carried out by
deleting the movement.

**Progression now has a step size, and an A/B decided it before the rules changed.** Same
data, two readers, only the Progression section differing: 1 of 33 loads outside the cap
against 11, and 3 validator errors against 13. Those rules are in `RULES_OF_CREATION.md`
and — on his ruling this session — in `skill-v2/SKILL.md` and the installed skill.

## First thing to do next session

**Do not generate week 7 for real. He is still training week 6** (sick, running long, first
PPL done, log not shared). Until week 6 is logged the store's last-carried loads are week
5's, which is correct but means a generated week 7 is anchored a week back.

Ask him for the week 6 log first. Then:

```sh
open -a OrbStack
go run ./cmd/dbingest      # once week 6's log exists
go run ./cmd/generate
```

**The UI design language proposal was not written this session** — his stated part 2. It is
still owed: `workouter/docs/design-language.md`, before any app code.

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

- **No whole week passes the current validator yet** — see the one-liner.
- **Generated weeks are not safe.** Every one put knee- or ankle-loading work the open issue's
  handling names into leg day; one raised a press inside the week under the shoulder issue.
  `cmd/generate` prints a warning when it writes a plan.
- **The return rule is not being followed.** No generated week brought
  `lying_triceps_extension` back. The list moved from the history block into the task after
  runs 1-2; no whole week has been generated since to show whether that helps.
- **Agent 2 does not exist.** `coachNotes` is empty; notes carry only the return sentence.
- **`SKILL.md` does not carry the return rule** — his edit; the paste-ready paragraph is in
  `review_doc.md` *Open 2026-09-15* item 11.
- **Asked for today, not built:** the constraints screen, adding or swapping an exercise in a
  session, a Generate Plan button. The button needs an endpoint (on `prompt.Context`) and a
  decision on how the phone reaches the API.
- **Item 17 (is a week *good*?) is not built,** and `weeks`' key `(week, kind)` cannot hold a
  generated plan beside a real one for the same week.
- **`performedOrder` still reaches no prompt.**
- **The app loses logged data in two ways today** — *Open 2026-09-15* items 1 and 2.

## Decisions owed by him

1. **The week 6 log.** He is still training it — sick, running long, first PPL done and not
   shared. Everything the store calls "last carried" is week 5 until it lands, so a week 7
   generated now is anchored a week back. Ask before generating.
2. **The week 3 `smith_machine_squat` row.** Recorded as 5kg because only the plates were
   counted; the note says the bar was 20kg, so the real load was 25 and week 3 → week 4 is
   25 → 25, not the +400% it reads as. Correcting it means editing his log. His data.
3. **Where his profile lives, and whether it goes into a repo.** Two hand-kept copies, no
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

**His order for the next session: make the API solid, then plan the design language.**

1. **The API, until it is solid.** The one real `cmd/generate` run above; a whole week passing
   the current validator; with decision 1, the joint-load check so the repair loop closes the
   safety gap; and the API items in `review_doc.md` *Open 2026-09-15* worth closing on the way
   (the history legend, the old prompt builders, binding Postgres to localhost).
2. **The design-language plan**, written as `workouter/docs/design-language.md` for him to react
   to — before any other app work.
3. The app's two data-loss bugs.
4. Add or swap an exercise (shape ruled 2026-08-06) and the constraints screen.
5. The Generate Plan endpoint on `prompt.Context` and the button: emulator against the local
   API, then EC2, then the emulator against EC2, then the phone. The button stays last, so an
   unsafe week is never one tap away.

## Version control

`task/context-builder` carries seven commits from 2026-09-15 on top of `cd8972e`, this
file's the last; nothing pushed. `../workouter` docs are on `docs/decisions-and-milestone-1`, not pushed. He
authorized commits on 2026-09-15 when verified; confirm again in a new session. No
`Co-Authored-By` or `Claude-Session` trailers, ruled 2026-09-07.
