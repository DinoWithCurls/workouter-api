# Where this is, as of 2026-09-07 (end of third session)

*Rewrite this file at the end of every session. It is the thing a new session
reads to find out what is true right now, and a stale one is worse than none.*

## In one line

**Phase 4 is done and the budget passes. `go run ./cmd/budget` exits 0 for the
first time in the project's life:** 5,318 content + 74 overhead + 2,000 reserve
= **7,392 against the 8,000 gate.** `RULES_OF_CREATION.md` is 1,087 tokens
against a 1,400 ceiling, written fresh, and `skill-v2/SKILL.md` is untouched.

**And the thing that was supposed to become measurable did, and the answer is
bad.** Agent 1's request is now *legal*. It is not *reliable*: the completion
budget that the gate leaves is 2,608 tokens, a decided week costs ~1,192, and
`reasoning_effort: low` has been observed spending 2,020 of the 2,608 before
writing a character. Every run this session ended on `length`.

## The state of each phase

| phase | what it is | state |
|---|---|---|
| 0 | three measurements — reasoning cost, cached tokens, strict json_schema | **RUN 2026-09-06.** Two of its three conclusions were retracted 09-07; a third figure (the reserve) is now known not to be a number at all |
| 1 | git init, schema, migration | **DONE 2026-09-07.** 6 tables, 9 implements / 72 movements / 1 person / 11 weeks |
| 2 | ingest — digests | **DONE 2026-09-07.** 87 digests, 8 dropped, 6 pain-flagged |
| 3 | context builder with the §5 budget asserted per block | **DONE 2026-09-07.** `go run ./cmd/budget` |
| 4 | `RULES_OF_CREATION.md` | **DONE 2026-09-07. 1,087 of 1,400, and the budget exits 0** |
| 5 | generate a day, then a week — **the milestone** | **next, and it is now the only blocker.** The day is probably the unit, not the warm-up — see below |
| 6 | validator as queries over the store | **BUILT 2026-09-07.** Calibrated against 6 real weeks |

## The one command that matters

```sh
go run ./cmd/budget            # assemble agent 1 from the store, assert, exit 1 if over
go run ./cmd/validate -all     # calibration: every stored plan, weeks 3-6 must pass clean
go run ./cmd/sections F.md     # per-section o200k_base cost of a markdown document
go run ./cmd/budget -reserve -completion 2608   # what a real call actually spends
go run ./cmd/budget -rules ../skill-v2/SKILL.md # measure the two rule documents against each other
```

Today's output, and it is the whole state of the system in one table:

```
block        bytes   tokens  ceiling    head
rules         4572     1087     1400     77%
person        2893      722      800     90%
library       3927     1064     1300     81%
ladders       1300      373      400     93%
history       4945     1918     2100     91%
task           555      151      500     30%
TOTAL        18204     5318     5500     96%

admission = 5318 content + 74 overhead + 2000 reserve = 7392, against 8000 TPM
```

## What changed on 2026-09-07 (third session)

Full argument in `../workouter/docs/decisions.md` — three entries dated today,
after the three from the second session.

**`RULES_OF_CREATION.md` exists, at the repo root, and `cmd/budget` reads it.**
1,087 tokens. Written fresh, and the writing proved that was right rather than
merely cheaper: of `SKILL.md`'s eight sections, **five have no counterpart at
all** — *Read before generating* is an act this reader cannot perform, *What may
be prescribed* is the filtered library arriving as a guarantee, *Output* is a
different output because agent 1 writes no prose, *Never* is `internal/validate`,
*Workflow* is a counter. `## Progression` crossed, at 885 → 689, and it crossed
as new text rather than as edits.

**§11's per-section table was re-measured before anything was cut against it.**
It was `bytes/4 × 1.177` and 15-21% high throughout. Real: Progression 885,
Read-before-generating 372, Variety 295, Workflow 238, What-may-be-prescribed
185, Output 157, Never 137, plus 116 of preamble nobody had listed.
**`go run ./cmd/sections` now prints this**, so the next person runs a command
instead of quoting a sentence.

**Rule 5 was lost, not relocated, and that is a data gap.** *"Check
`performedOrder` before calling anything a regression"* cannot be given to this
reader: `performedOrder` is parsed into `model.LogExercise` and stored nowhere —
no column, no digest field, no line of the history block. A rule whose evidence
is absent from the prompt cannot be followed. Item 13 of *Open 2026-09-07*.

**Two facts moved out of the rules and into the blocks**, which is where §11 says
facts live:

- **the output shape is in the `task` block** — one line of example JSON with all
  five fields, after the first generated week reasoned *"Use schema unknown but
  likely like…"* and emitted `targetSets: 0` on all thirty slots. 68 → 151.
- **the history block carries a legend** — `w5d2`, `xN`, `dropped`, `(asked N)`
  were compactions the reader had no way to decode, and decoding is not
  judgment. 1,872 → 1,918.

**Item 12 is ruled.** Two independent documents for two readers, allowed to
diverge. `SKILL.md` is authoritative for the *judgment*; `RULES_OF_CREATION.md`
is authoritative for *what agent 1 is told*. Re-derivation by hand was never
available — three of `SKILL.md`'s sections have no legal image in the other
document. What is owed instead: a change to `## Progression` is either carried
across or recorded as one of three named divergence shapes. The register is the
decisions entry, not the rules file, because that file is a prompt block and
every line in it is paid for on every request.

## The measurement that matters more than Phase 4 did

Phase 4 was supposed to make the reserve measurable by leaving room for an
answer. It did, and the answer replaced one wrong number with two.

**`reasoning_effort: low` is not a bound.** Four calls, same model, same task:

| prompt | max_completion | reasoning | content | finish |
|---|---|---|---|---|
| 6,484 (pre-Phase-4) | 1,439 | **103** | 255 | `stop` |
| 5,305 | 2,000 | **1,852** | 138 | `length` |
| 5,305 | 2,621 | **936** | 1,676 | `length` |
| 5,318 | 2,608 | **2,020** | 579 | `length` |

The variance at fixed difficulty is larger than the whole reserve. 2,000 is
exceeded by a single sample, so there is no number to provision against.

**`medium` is unusable on the free tier.** It spent 2,618 tokens thinking and had
emitted nothing, against a completion budget that can never exceed 2,608 at this
prompt size. That closes the question with a verdict rather than a number.

**A decided week is 1,192 tokens, not 255.** Real week 6, 33 slots, reduced to
agent 1's five fields: 1,192 minified, 1,898 pretty-printed. §4's "~255 tokens of
decisions" was measured off a reply that had been *truncated* at 255. The task
block now asks for compact JSON — 15 prompt tokens buying ~700 of completion —
and the best run was still writing day 6 when it ran out.

**So the lever is not the reserve and not the rules. It is asking for less per
request.** Phase 5 already reads "generate a day, then a week"; this is the
argument for the **day being the shipped unit rather than the rehearsal** — ~200
tokens of output, a smaller thing to reason about, against a prompt assembled
once. Deferred to Phase 5 rather than decided here, because it changes what agent
1 *is*. Item 14 of *Open 2026-09-07*.

## What to do first, in order

**Phase 5 — the day as the unit.** Decide item 14 first, because everything else
in the phase hangs off it. Then the skeleton: six days, slot count, slot intent
and its rep band, ordering, candidates ranked by staleness. It lands in the
`task` block, which costs 151 against a ceiling of 500 sized for the ~400 the
skeleton will need. The first generated week wrote three identical pairs of days
and no Saturday because nothing gave it a shape.

**Then strict `json_schema`.** Its cost is the schema itself and is still
unmeasured — do not assume it is the 27 tokens `json_object` costs. It removes
the invented field names (`day` for `dayNumber`, `repRange` for `targetReps`)
that the validator currently reports as findings.

**Then the milestone: N samples, judged by `internal/validate` and by him.**

Re-running anything from clean:

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest
go run ./cmd/budget
```

## What is not yet true

- **The milestone is not answered.** No run has finished a week. Every call this
  session stopped on `length`, and the one week that exists (2026-09-07, before
  Phase 4) has a validator verdict of 34 errors and 3 warnings — evidence for §6,
  not a verdict on the model.
- **A legal request is not a reliable one.** Phase 4 bought admission. It did not
  buy completion, and those are different claims.
- **`prompt.Agent1Reserve` is still 2,000 and it is known not to be a bound.**
  Left deliberately: cutting it makes the truncation worse and raising it is
  illegal against the gate. The fix is item 14, not a different constant.
- **Nothing has ever written to the `rules` table.** `cmd/budget` reads
  `RULES_OF_CREATION.md` from disk, and `-rules` points anywhere, which is how
  the two documents are measured against each other.
- **Agent 2 does not exist**, and only one row of its ledger is now measured: the
  decided week is 1,192. Note discipline (~550) and the agent 2 prompt (~2,000)
  are still `bytes/4 × 1.177` — the retired ratio.
- **`performedOrder` reaches no prompt**, so agent 1 can call a fourth-in-the-day
  lift a regression and nothing contradicts it.
- **The constraints screen still does not exist.** Two issues are holding his
  loads, each with a written clearing condition, and the app shows neither. It is
  the oldest live defect in the project and it is a product one.
- `api.groq.com` is reachable from Claude Code on the Mac and **not** from the
  Cowork device bridge. Every `go run` and every real call happens on the Mac.
  Docker is OrbStack and may need `open -a OrbStack` before `docker compose up`.

## What is owed, and by whom

Settled today, in `../workouter/docs/decisions.md` (three entries): Phase 4 and
the fresh rewrite; item 12's authority ruling; the reasoning-variance and
decided-week measurements. `generation-design.md` §5 rows are corrected in place
and §11 is marked done with the real per-section numbers.

Closed in `../workouter/review_doc.md`: **item 6** (medium reasoning — closed by
verdict, there is no room for it) and **item 12** (document authority — ruled).

New today, items 13-15 of *Open 2026-09-07*: `performedOrder` is stored nowhere
so rule 5 cannot be given; the day is probably the request unit; the reserve
constant is not a bound and should not be re-measured again.

Items 1-3 stand and are unchanged — **the constraints screen is still the oldest
live defect.** Items 4, 5, 7-11 stand. Still open from *2026-09-04*, all owed by
the app: one outcome channel; the effective implement on export (107 of 122
logged rows); day-level notes. Still parked: `issues` and everything in
`generation-design.md` §9, until week 6 is trained.

## Version control — this session is committed, and one commit is mislabelled

Everything is on `task/context-builder`, off `5ef5e7b`; `main` is untouched.
**Do not commit without asking him first**, and **no `Co-Authored-By:` and no
`Claude-Session:` trailers** — ruled 2026-09-07.

**One commit does not contain what its message says.** `cb54b78`, "§11: the
filesystem was the problem, not the skill's advantage", is a documentation edit
made from a parallel Cowork session that ran `git add -A` while this session was
mid-Phase-4. It swept in `RULES_OF_CREATION.md` (then half-written),
`cmd/sections`, and the first round of changes to `cmd/budget` and
`internal/prompt/store.go`. **Nothing was lost or overwritten** — the files on
disk stayed current and this session kept editing them — but Phase 4's work is
split across a commit that claims to be about prose and the two that follow it.
Not rewritten, because the history was live at the time. Fix it at cleanup or
leave it; the record of what actually happened is this paragraph.

The rest of Phase 4 is committed as its own commits: the compact-output
instruction, `-completion` on `cmd/budget`, and the docs and this file. The four
run files under `runs/` remain gitignored and uncommitted.

Still deferred, both decidable now: whether to squash `0001`-`0004` into one
`0001_init.sql`, and whether `runs/` stays gitignored while this file cites four
of its files as the record for the numbers above.

**A documents cleanup is coming, and it is his** — item 11 of *Open 2026-09-07*.
**Propose, never delete**, and `decisions.md` entries are never deleted at all.
