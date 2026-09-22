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
| `step-size` | a load climbing more than one step on its implement's ladder (was a 10% cap until late 2026-09-16) |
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

**Make generation repeatable (TRACKER B13), his ruling at the end of 2026-09-16.** Two
week-7 runs on the same inputs failed in two different ways. No more runs until that's
designed. Read `../TRACKER.md` first: it is the running list and log.

**Start from the playground:** `python3 ../run-explorer/playground.py`, then
http://localhost:8765 (or "playground" in `../.claude/launch.json`). It runs the real
`cmd/budget` and `cmd/validate` on edited rules and check settings, and estimates what
moving each decision (exercises, order, equipment, sets, reps, load) from the model to
code would do. First reading: loads in code halves the week's expected tokens (42.7k →
21.5k), drops 1,155 rules tokens and the ladders block, and removes the errors in 4 of the 9
wrong answers. `../run-explorer/index.html` replays today's 11 real calls; the 15:36 and
15:39 Push asks had identical inputs and share 2 of 10 exercises.

**Do not ask him for the week 6 log.** He is still training it and asked not to be chased.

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
go run ./cmd/validate -all          # calibration: exits 0 only if the errors match cmd/validate/calibration.txt (31, each with a reason)
go run ./cmd/validate -file f.json -week 7 -max-steps 2 -assist-share 0.6 -json   # try a setting
go run ./cmd/validate -all -pin     # re-pin after reviewing a NEW or GONE line; give every new pin a reason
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

None open. *Closed 2026-09-16, end of session:* Smith squats and calf raises stay `light`;
the profile moves into the database and the finished product has no `user-profile.json`
(`decisions.md`, last entry).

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

**Reordered by him, 2026-09-16 (late): the backend is finished first, then the app.** App
work does not start until he says so.

**Backend, to be sure of it:**

1. ~~Calibration~~ **done 2026-09-16.** Three false alarms fixed (history now keeps the
   week's top load and flags an outgrown implement, migration 0007; a lighter second slot
   beside a held one is not a reduction), and `-all` compares against 31 reviewed pins.
2. **Regenerate week 7: two failed runs on 2026-09-16, ~42k tokens, no week.** Run 1
   (`runs/20260916-153601-*`) was refused on its last pair: `budget` measured pairs with
   no other day decided, and the real task block was 504 > 500. Fixed: `budget` measures
   the worst case, `generate` preflights before spending, task ceiling 650. Run 2
   (`-153913-*`) failed days 2/5 on `first-load`: the repair was told 5kg of assist was
   wrong but not what was right, and went 5 → 10 → 5. The message now names the passing
   number (50kg). Not rerun: he stopped runs until B13 is designed.
3. **Agent 2**, the prose pass. Milestone 1 waits on this.
4. **Decouple the store from one person** (ruled above): `person_id` on `weeks` and
   `week_digests`, a per-person gym, `personID` from the request rather than a const, and
   the profile given a schema: what a user must provide, what is optional, and what is derived.
5. **The Generate endpoint** on `prompt.Context`, person-keyed from the start.
6. Cheap leftovers: return rule into `SKILL.md` (item 11), the `dropped` legend (item 5).

**App, afterwards, in his order:** (1) data-loss bugs (`review_doc.md` items 1-3; they
can eat sets he is logging now, so this is the one to watch); (2) UI revamp: motion, flow,
and whether native Kotlin beats React Native (`design-language.md` is part of this);
(3) a profile page for his issues and his stats; (4) the Generate button, which completes
the backend connection (emulator, then EC2, then phone); (5) adding extra exercises to a
day's log; (6) more to come.

## Version control

`task/context-builder` carries the 2026-09-15 and 2026-09-16 work on top of `cd8972e`,
and `../workouter`'s docs are on `docs/decisions-and-milestone-1`. **Both were pushed**,
last on 2026-09-17 at 04:06, and match their remotes; `main` has not moved in either repo.
*(Corrected 2026-09-21: this said "nothing pushed".)* He authorized commits on 2026-09-15
when verified; confirm again in a new session. No `Co-Authored-By` or `Claude-Session`
trailers, ruled 2026-09-07.
