# Where this is, as of 2026-09-07 (end of second session)

*Rewrite this file at the end of every session. It is the thing a new session
reads to find out what is true right now, and a stale one is worse than none.*

## In one line

**Phase 3 is built and it runs: the context builder reads the store, projects
the person, filters the library, and asserts a per-block token ceiling that
fails loudly.** It fails right now, on one block, and that block is `rules`.
Every other block fits. Along the way every token figure in the design was
re-measured with a real tokenizer and every one of them was wrong.

**And the model has written a week** — the first time it has been handed the
real context. Structurally sound, substantively poor, and every failure maps to
a §6 item that code is supposed to own and does not yet.

## The state of each phase

| phase | what it is | state |
|---|---|---|
| 0 | three measurements — reasoning cost, cached tokens, strict json_schema | **RUN 2026-09-06.** Two of its three conclusions are now **retracted** — see below |
| 1 | git init, schema, migration | **DONE 2026-09-07.** 6 tables, 9 implements / 72 movements / 1 person / 11 weeks |
| 2 | ingest — digests | **DONE 2026-09-07.** 87 digests, 8 dropped, 6 pain-flagged |
| 3 | context builder with the §5 budget asserted per block | **DONE 2026-09-07.** `go run ./cmd/budget` |
| 4 | `RULES_OF_CREATION.md` | **next, and it is the only blocker** — still not started |
| 5 | generate a day, then a week — **the milestone** | not started. One unofficial run exists |
| 6 | validator as queries over the store | **BUILT 2026-09-07, out of order.** Calibrated against 6 real weeks |

## The one command that matters

```sh
go run ./cmd/validate -all     # calibration: every stored plan, weeks 3-6 must pass clean
go run ./cmd/validate -file runs/<x>.json   # check a generated week
go run ./cmd/budget            # assemble agent 1 from the store, assert, exit 1 if over
go run ./cmd/budget -meter     # re-run the tokenizer calibration against Groq
go run ./cmd/budget -reserve   # measure what reasoning costs at the real prompt size
go run ./cmd/budget -cap 2     # what the history block costs at a different cap
```

Today's output, and it is the whole state of the system in one table:

```
block        bytes   tokens  ceiling    head  growth term
rules         9883     2385     1400    170%  ** OVER **
person        2893      722      800     90%
library       3927     1064     1300     81%
ladders       1300      373      400     93%
history       4783     1872     2100     89%
task           261       68      500     13%
TOTAL        23059     6487     5500    117%  (blocks sum to 6484; +3 for separators)
```

**`rules` is the only thing between agent 1 and a legal request.** The other
five total 4,099 against the 5,500 ceiling, leaving 1,401, and the rules ceiling
is 1,400. If `RULES_OF_CREATION.md` hits its target, agent 1 fits with one token
to spare and **nothing else has to move.** That is why Phase 4 is next and why
it is now the only blocker rather than merely the last thing.

## What changed on 2026-09-07 (second session)

Full argument in `../workouter/docs/decisions.md` — three entries dated today.

**`×1.177 over bytes/4` is retired.** `internal/tokens` counts with o200k_base,
calibrated against the real endpoint before it was trusted: local count and
Groq's `prompt_tokens` differ by a **constant 71** across payloads from 0 to
6,487 tokens. So the count is exact and the chat template is a fixed cost, not a
rate. Every figure in `generation-design.md` §2 was 15-21% high.

- **SKILL.md is 2,385, not 2,893.** The 09-06 review item is closed and neither
  of the two figures it asked us to choose between was right.
- **Admission counts 74, `prompt_tokens` reports 71.** Three tokens, and they
  caused a real 413 while this was being measured.
- **`response_format: json_object` costs 27 prompt tokens.** Strict `json_schema`
  costs the schema instead and is unmeasured — do not assume it is 27.

**§5 was not a budget.** Three of its six "measured today" figures were
measurements of blocks nobody had written: `person` read "350 distilled" while
the builder sent the file whole, `ladders` read "~150 rungs only" while the
renderer sent the whole basis prose. The first real assembly was **7,776**.

**The builder now selects.** `person` 1,892 → 722, with every profile key either
sent or dropped *with a reason in the code* and an unruled key an error. The
`text`/`handling`/`clearsWhen` of every live issue go whole and unsummarised —
they are what holds his loads. Excluded movements are filtered out of the library
(72 → 68), which is §6's "do not prescribe these four" becoming a guarantee.
`ladders` 481 → 373 by keeping the first two sentences of each basis.

**Two Phase 0 conclusions are retracted.** At agent 1's real prompt:
`reasoning_effort: low` costs 103 tokens of reasoning; **medium spent 1,439 and
never finished.** "Reasoning costs almost nothing" and "the effort knob is free"
were artefacts of a 140-token toy prompt. The 09-06 entry named this as its own
exit condition and the condition has fired. **The reserve stays at 2,000.**

**`history` is a growth term and §5 said it is not.** The cap bounds weeks per
movement; the block is (movements ever logged) × cap. Cap 3 → 1,872, cap 2 →
1,499, cap 1 → 892, all measured.

Also: `Ladders` was rendering from an unsorted map, so the prompt differed run to
run — a builder that asserts a budget has to produce the same bytes for the same
inputs. Fixed. And `Request.Tokens()` now counts what is actually sent rather
than summing the blocks; the separators are 3 tokens.

## What the model wrote

`runs/20260907-184736-agent1-reserve-low.json`. Six days, Push/Pull/Legs ×2,
five exercises each, real patternIds, finished on `stop`.

**It reads the history well** — checked against `week_digests`, not assumed.
`lat_pulldown` at 30 is his weeks 4-5 held; `incline_chest_press` at 7.5 is his
week 5 held, and that is the movement carrying the live front-shoulder override
that says *do not increase pressing*. No leg_press and no squat with the knee
issue open.

**It fails in four ways and three of them are code's job, not the model's:**
days 4-6 are byte-identical copies of days 1-3; two loads are off-rung
(`bicep_curl` 5.5, `assisted_pullup` 0); there is no 8-exercise Saturday; and
`seated_calf_raise` is prescribed with an open achilles issue. Its reasoning
block says *"Use schema unknown but likely like..."* — it guessed the output
shape, because nothing gave it one.

## The validator, and why it exists before phases 4 and 5

**Built out of order, deliberately.** It depends only on the store, not on
`RULES_OF_CREATION.md` and not on the skeleton, and there are six weeks of
ground truth in the store that will never be cheaper to calibrate against.
Phases 4 and 5 are **not** done.

**The 2026-08-30 calibration rule earned its keep on the first run.** Real week
4 is known-good, so a check that fails it is a wrong check. Week 4 failed nine
times and all nine were wrong checks — fixed-rep targets, `"20 min"`, the
session budget being a budget rather than a count, cardio having no ladder, a
plank having no weight, and rule 4 being applied to a plan written before the
issue was reported. `HeldAt` now carries `SinceWeek` for that last one.

After the fixes: **weeks 3, 4, 5 and 6 pass clean.** Weeks 1 and 2 fail on the
six retired patternIds and on four genuinely off-rung loads in week 1 — `shrug`
16, `bicep_curl` 8, `hammer_curl` 8, `overhead_triceps_extension` 12, against a
dumbbell ladder of 2.5/3/5/7.5/10/12.5/15/17.5/20. Week 1 prescribed weights
this gym does not own, and nobody had ever checked.

On the generated week it found everything a hand pass found **plus one thing the
hand pass missed: `targetSets` is 0 on all thirty slots.** The model never
emitted sets. That is the argument for the validator in one line.

## What to do first, in order

**Phase 4 — `RULES_OF_CREATION.md`, to a 1,400-token ceiling.** It is now the
only thing blocking a legal agent 1 request, and the budget is exact rather than
estimated for the first time.

**It is written fresh, not compressed out of `SKILL.md`.** Two reasons, neither
of them length: the process that safely produces plans today is not to be
disturbed, so `SKILL.md` keeps running unchanged; and the store has already
answered, server-side and before assembly, the questions the rules would
otherwise teach the model to ask — which is what makes 1,400 reachable. The
2,385 is a measurement of what the same judgment costs a reader that *fetches*,
not a source text to trim. The two documents need different structures:
`## Read before generating` has no counterpart at all, because its whole subject
is an act the new reader cannot perform. Facts belong in the blocks, enforcement
belongs in `internal/validate`, and what is left is the rules. `## Progression`
is the judgment and is the part that stays.

1,400 is a **ceiling, not a target.** If the judgment fits in less, the
remainder is headroom for the schema — which still has to land somewhere. Put it
in the `task` block (budgeted 500, costing 68), not in `rules`: the first
generated week reasoned *"Use schema unknown but likely like…"* and emitted
`targetSets: 0` on all thirty slots, so the output shape is a real gap and not a
tidiness point.

§2's section breakdown (Progression 1,072, Read-before-generating 432, Variety
370, Workflow 266, What may be prescribed 226, Output 189, Never 171) is itself
`× 1.177` inflated and should be re-measured with `internal/tokens` before
anything is sized against it.

**Never edit `skill-v2/SKILL.md`.** And note that whether it or
`RULES_OF_CREATION.md` is authoritative when a rule changes is **unruled** —
item 12 of *Open 2026-09-07*. Decide it while writing Phase 4.

**Then, immediately: re-measure medium-effort reasoning.** It is unbounded
today and cannot be measured until the prompt is small enough to leave room for
the answer. It decides whether medium is usable at all.

**Then Phase 5.** The skeleton is the biggest lever the first run identified:
six days, slot count, slot intent and its rep band, ordering, candidates ranked
by staleness. The `task` block is budgeted 500 and costs 68 — the room is there.

Re-running anything from clean:

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest
go run ./cmd/budget
```

## What is not yet true

- **The milestone is not answered.** One week exists, produced without a
  skeleton, without a schema and without the rules rewritten. It now has a
  verdict — 34 errors, 3 warnings — but a verdict on a week generated without
  three of the four things that are supposed to make it right is evidence for
  §6, not a verdict on the model.
- **Phases 4 and 5 are not started.** Phase 6 was built before them because the
  question "can we test the week response" did not depend on either.
- **Agent 1 cannot legally run.** 6,487 + 74 + 2,000 = 8,561 against an 8,000
  gate. It becomes legal when `rules` reaches 1,400.
- **Nothing has ever been written to `rules` or to `week_digests` by anything
  but `dbingest`.** The `rules` table is still empty; the builder reads
  `skill-v2/SKILL.md`, and that is named in the code rather than hidden.
- **Agent 2 does not exist**, and its half of the §5 ledger (1,231 / ~550 /
  ~2,000) is still `bytes/4 × 1.177` — the retired ratio. Re-measure it when
  agent 2 is built; do not carry it forward as though it were measured.
- **Medium-effort reasoning is unbounded.** 1,439 is a floor.
- `api.groq.com` is reachable from Claude Code on the Mac and **not** from the
  Cowork device bridge. Every `go run` and every real call happens on the Mac.

## What is owed, and by whom

Settled today, in `../workouter/docs/decisions.md` (three entries): the tokenizer
and the reset ledger; the reasoning retraction; the first generated week.
`generation-design.md` §2 is marked superseded in place and **§5 is rewritten**.

Open in `../workouter/review_doc.md` under *Open 2026-09-07*, items 4-7 added
today: `basisShort` belongs in the data rather than in a string function; agent
2's half of the ledger is unmeasured; medium reasoning is unbounded; the
skeleton is missing from the task block.

Items 1-3 of that section stand and are unchanged — **the constraints screen is
still the oldest live defect in the project and it is a product one.** Two issues
are holding his loads and the app shows neither, while the API now reads both of
them correctly enough to hold a press. That gap got wider today, not narrower.

*2026-09-06* is now fully closed. Items 1 and 2 (the SKILL.md figure, the
reserve) were answered by measurement. Item 3, `checkDay` never checking the
rung, is answered by `internal/validate` superseding it — `cmd/probe0`'s copy
should be deleted rather than fixed, which is item 10 of *Open 2026-09-07*.

New today, items 8-10 of *Open 2026-09-07*: the rung check can be sharpened by
the app exporting the effective implement; two real defects the validator
correctly declines to catch because they are the skeleton's job; and
`checkDay`'s deletion.

Still open from *2026-09-04*, all owed by the app: one outcome channel; the
effective implement on export (107 of 122 logged rows); day-level notes.

Still parked: `issues` and everything in `generation-design.md` §9, until week 6
is trained.

## Version control — Phase 3 is committed on `task/context-builder`

**Committed 2026-09-07, on his instruction, as five commits off `5ef5e7b`:**
the store; ingest; the tokenizer and the budget assertion; the validator;
STATE.md and .gitignore. `main` is untouched and stays at `5ef5e7b` — the
branch is where this work lives until he merges it. The working tree is clean.

The `runs/` question is closed: he is the only person with access to the repo,
so a fresh clone having no evidence for the cited numbers costs nothing. The
files stay gitignored and this file keeps citing them.

**Still deferred: whether to squash `0001`-`0004` into one `0001_init.sql`.**
Phase 3 did not move the schema, which was the condition for deciding. It is
decidable now, and it is cosmetic either way — the argument for each migration
is in `decisions.md` regardless.

**A documents cleanup is coming, and it is his.** He plans to add the graphify
skill and then prune every document that is stale, useless or contrary to the
project. Both repos are in scope, including the superseded docs this file and
AGENTS.md point at. Details and the do-not-touch list are item 11 of
*Open 2026-09-07* in `../workouter/review_doc.md`. **Propose, never delete**,
and `decisions.md` entries are never deleted at all.

### The record of what was held, and why



**Deliberate, and reaffirmed.** The last commit is `5ef5e7b`; two sessions of
work are in the working tree. Ruled 09-07: hold until the backend is stable
through Phase 3. **Phase 3 is now done**, so the condition has been met — but do
not commit without asking him first.

One thing changed that a commit has to account for: **the module has a second
dependency.** `github.com/tiktoken-go/tokenizer` (with `dlclark/regexp2`), for
o200k_base. It is what makes every number in this file exact rather than
estimated, and the alternative was a Groq call per assertion.

Hygiene from the first session still holds (`.env` ignored, `.env.*` covered,
binaries ignored by name); `/budget` and `/validate` have been added to that list.

**Two calls still deferred to commit time:**

1. **`runs/` is gitignored, but this file cites two run files as the record**
   (`20260906-184100-probe0-phase0.json` and
   `20260907-184736-agent1-reserve-low.json`). A fresh clone has no evidence for
   the numbers the design rests on. Either commit those files or stop citing
   them as the record.
2. **Whether to squash `0001`-`0004` into one `0001_init.sql`.** Phase 3 did not
   move the schema, which was the condition for deciding this. It is decidable
   now.
