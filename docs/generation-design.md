# Generation design — the measured version

**Status:** design, agreed in session 2026-09-02. Nothing built.
**Supersedes:** the running order in `milestone-1-plan.md` §"Running order", and the
block-size table in its §"Why it hasn't". Both were bytes/4 estimates or scaled
guesses; every number here is measured against the real files.
**Does not supersede:** the rulings in `../../workouter/docs/decisions.md`. Where this
document and a ruling disagree, the ruling wins and this document is wrong.

---

## 0. Scope, in one paragraph

Milestone 1 asks whether a small non-Claude model, constrained to the schema, can
produce a week as good as the one he actually trained. This document is how the
request gets built so that question can be asked at all: what goes in the database,
what the context builder assembles, where the model's judgment starts and stops, and
what the frontend owes the ingest. It does not cover deployment, auth, or the app's
network layer.

---

## 1. Three measured facts that changed the design

**1. `gpt-oss-120b` is a reasoning model, and reasoning tokens are spent out of the
completion budget that is checked at admission.** `reasoning_effort` is low/medium/high;
`reasoning_format: hidden` suppresses display, not generation. Every earlier estimate
reserved for the output JSON and nothing for the thinking. This is the largest
unpriced term in the whole project.

**2. A cache hit does not lower the admission number.** Groq's docs: cached tokens
"are subtracted from your limits *after processing*." The 08-31 rejection confirms the
formula — `prompt 9,591 + max_completion 1 = Requested 9,592`. Prefix caching buys
cost and post-hoc TPM. It buys **zero headroom at the gate**. Keep the stable-first
block order; do not let it earn the static block any slack.

**3. Tool calling and strict `json_schema` are both supported** on this model —
gpt-oss-120b is one of three on Groq with constrained decoding. Parallel tool calls
are not supported. Free tier confirmed at 30 RPM / 8,000 TPM / 1,000 RPD / 200,000 TPD,
and nothing on the free tier exceeds 8,000 TPM that can also do custom tools.

**Consequence:** the day-scoped request as designed in `milestone-1-plan.md` does not
comfortably fit. Measured for a push day — rules 2,461, person 1,803, library 513,
ladders 483, history 670, task 150 — the total is **6,080, not ~4,700**. Add 508 for a
day of plan JSON and any reserve for reasoning at all, and it is at or over the gate.

---

## 2. Where the tokens actually are

**Superseded 2026-09-07.** Every figure in this section is `×1.177 over bytes/4` and
runs 15-21% high; the ratio was measured once on 2026-08-31 and then applied to prose,
JSON and rendered tables alike. Real counts are in §5 and come from `internal/tokens`.
The table is kept because the *shape* of the finding survived re-measurement — rules
and person really are most of the request, and history really is the small end — but
**no number in it is to be quoted.**

| block | measured | note |
|---|---|---|
| `rules` — SKILL.md verbatim | ~~2,893~~ **2,385** | of which `## Progression` is 1,072 (also inflated) |
| `person` — user-profile.json raw | ~~2,389~~ **1,892** | of which `openIssues` is ~460 |
| `library` — projected, all 72 | ~~1,221~~ **1,064** at 68 (4 excluded) | push-filtered 513 · pull 420 · legs 478, all inflated |
| `ladders` — all 9 implements | ~~497~~ **481** | the `basis` prose is the block, and it was right |
| `history` — 30 movements, 87 digest rows | ~~2,358~~ | cap 3 → **1,872** · cap 2 → **1,499** · cap 1 → **892** |

`rules` + `person` is **70% of a day-scoped request**. History — the block the digest
was written for, the one that grows every week — is **11%, and already capped**.
The project has been optimising the wrong term.

`SKILL.md` by section: Progression 1,072 · Read-before-generating 432 · Variety and
ordering 370 · Workflow 266 · What may be prescribed 226 · Output 189 · Never 171.

`user-profile.json` by key: openIssues 919 · openIssuesNote 286 · excludedMovements 208
· retiredIssues 157 · schedule 124 · availability 107 · ruledOutEquipment 107 ·
inventoryStatus 78 · note 65 · deferredInPractice 52 · body 36 · goals 32.

---

## 3. The shape

```
   app ───── log JSON ─────┐
                           │
                  ┌────────▼──────────────────────────────┐
                  │  INGEST — write-time distillation     │
                  │   · week digest per movement          │
                  │   · load-drop classification          │
                  │   · ladder / consolidation state      │
                  │   · issue resolution      [DEFERRED]  │
                  └────────┬──────────────────────────────┘
                           │
                    ┌──────▼──────┐
                    │  POSTGRES   │   authoritative (2026-09-01)
                    └──────┬──────┘
                           │
                  ┌────────▼──────────────────────────────┐
                  │  CONTEXT BUILDER — deterministic.     │
                  │  Asserts a token budget per block and │
                  │  FAILS LOUDLY rather than growing.    │
                  └────────┬──────────────────────────────┘
                           │
                ┌──────────▼────────────┐
                │  AGENT 1 — decisions  │  ~4,900 in · ~255 out
                │  per slot: movement,  │  carries rules, history,
                │  load, reps           │  ladders, candidates
                └──────────┬────────────┘
                           │  255 tokens, machine-readable
                    ┌──────▼──────┐
                    │  VALIDATOR  │  ◄── the cheapest place to fail
                    └──────┬──────┘
                           │
                ┌──────────▼────────────┐
                │  AGENT 2 — prose      │  ~1,900 in · ~1,500 out
                │  notes + coachNotes.  │  no rules, no ladders,
                │  Never a number.      │  no library, no history
                └──────────┬────────────┘
                           │
                    ┌──────▼──────┐
                    │   RENDER    │  code assembles the Plan JSON
                    └──────┬──────┘
                           │
   app ◄──── plan JSON ────┘
```

---

## 4. Why two agents

**55% of the output is prose.** Week 6's plan JSON is 2,739 tokens. Strip `coachNotes`
and every per-exercise `notes` and it is **1,231**; the prose is **1,508**. The
decisions alone — 33 slots of movement, load and reps — are **255 tokens for the whole
week**.

Today one call carries ~6,000 tokens of progression rules, history and ladders, and
then spends more than half its output budget writing sentences that needed none of it.
Splitting on **judgment versus voice** stops that.

| | agent 1 — decisions | agent 2 — prose |
|---|---|---|
| carries | rules, history, ladders, candidates, week-state | the decided week, note discipline, why each load moved |
| emits | ~255 tok of decisions | ~1,508 tok of notes |
| prompt | ~4,900 | ~1,900 |
| reserve | ~2,000 | ~2,500 |
| **total** | **~6,900** | **~4,400** |

Both clear 8,000, and **week-at-once comes back**. The coherence objection that killed
it was never really about tokens — it was about a 9,591-token request that was large
for the wrong reasons.

Three rules fall out of the split:

- **Agent 2 must not be able to change a number.** It receives the week, returns prose
  keyed to slots, and code merges. A note-writer that can edit a validated decision
  fails invisibly.
- **The validator runs between them**, on 255 tokens of machine-readable decisions,
  before anyone spends a call writing prose about a week that is wrong.
- **The whole notes discipline leaves agent 1** — the `coachNotes` cap, "don't restate
  generic technique", "say in one line when something was rotated in". That is agent 2's
  brief, and it takes `## Output` (189) with it.

This also explains an old defect: `coachNotes` has always been written by whatever had
the entire world in context, which is why it drifts toward explaining the system
instead of saying what to do today.

---

## 5. The token budget, and the thing that enforces it

The failure this design exists to prevent is not "the prompt is big". It is **"the
prompt grew and nobody noticed"**. So the budget is a checked-in artefact and the
builder asserts against it.

**Every figure below was re-measured on 2026-09-07 with a real tokenizer**
(`internal/tokens`, o200k_base, calibrated to the token against Groq — the delta is a
constant 71 across payloads from 0 to 6,487 tokens). The `×1.177 over bytes/4` ratio
that produced the previous version of this table is retired; it overstated by 15-21%.
The command is `go run ./cmd/budget`, and `-meter` re-runs the calibration.

| block | agent | ceiling | measured 2026-09-07 | growth term |
|---|---|---|---|---|
| rules | 1 | **1,400** | **1,087** — RULES_OF_CREATION.md, written fresh at Phase 4 | accretes with every ruling |
| person | 1 | **800** | **722** projected | ~230 per live open issue |
| library | 1 | **1,300** | **1,064** — 68 movements, 4 excluded | new movements, slow |
| ladders | 1 | **400** | **373** — rungs ~90, basis clause the rest | new implements, rare |
| history | 1 | **2,100** | **1,918** at cap 3, legend included | **(movements logged) × cap — it IS a growth term** |
| week-state + skeleton | 1 | **500** | **151** — brief + output shape; the skeleton is not built | none |
| **agent 1 prompt** | | **5,500** | **5,318** — legal since Phase 4; `go run ./cmd/budget` exits 0 | |
| reserve (reasoning + 255) | 1 | **2,000** | **not a bound.** low ranges 103-2,020 across four calls; medium spends 2,618 and emits nothing | reasoning_effort |
| decided week | 2 | **1,400** | **1,192 measured** (real week 6, 33 slots, minified; 1,898 pretty) | slot count |
| note discipline + reasons | 2 | **600** | ~550 — unverified | none |
| **agent 2 prompt** | | **2,000** | unverified — agent 2 does not exist | |

Admission is `content + 74 + max_completion_tokens` against 8,000 TPM. Note the 74:
what the **gate** counts is three tokens more than what comes back as `prompt_tokens`
(71), and those three caused a real 413 while this was being measured.

**Three of the old "measured today" figures were measurements of blocks that had never
been written.** `person` was carried as "350 distilled (from 2,389)" while the builder
sent the file whole; `ladders` as "~150 rungs only" while the renderer sent the basis
prose. The old agent 1 total of ~4,900 was not a measurement of anything that existed.
The first real assembly, before any of this session's cuts, was **7,776**.

**The ceilings do not sum to 5,500, and that is deliberate.** The old table summed
exactly, which reads as design and was arithmetic: every block at its ceiling at once
is not a state this system has to survive. A per-block ceiling is an alarm about that
block's growth term; the total is asserted separately.

**Amended 2026-09-07 (Phase 4).** `rules` is 1,087 and agent 1 is legal:
5,318 + 74 + 2,000 = 7,392 against 8,000. Two further things this table got wrong and the
measurements that replaced them are in `decisions.md` — **the reserve is not a
provisionable number** (`low` spans 103 to 2,020 tokens of reasoning on the same prompt,
`medium` cannot finish at all), and **the decided week is 1,192 tokens rather than 255**,
because the 255 was measured off a reply that had been truncated at 255. A legal request
is not a reliable one; see item 14 of *Open 2026-09-07*.

The paragraph below is the pre-Phase-4 state and is kept as the record.

**Where agent 1 stood: `rules` was the only thing between it and a legal request.**
The other five blocks total 4,099 against a 5,500 ceiling, leaving **1,401** — and the
rules ceiling is 1,400. If `RULES_OF_CREATION.md` hits its target, agent 1 fits with a
token to spare. Nothing else has to move.

**The rule: the builder computes each block, checks it against its ceiling, and returns
an error naming the block if it is over.** It never trims silently and it never sends
an oversize request to find out. A block that outgrows its ceiling is a design decision
owed, surfaced at the moment it happens rather than as a 413 six weeks later. This is
built: `prompt.Request.Check`, exercised by `go run ./cmd/budget`, which exits 1.

---

## 6. The boundary — what code owns, what the model owns

Everything mechanical moves out of the prompt and into code. The prompt shrinks and
the guarantee gets *stronger*, because a check is a guarantee and an instruction is a
hope.

| today, sent as prose | becomes |
|---|---|
| "never invent a patternId" | strict `json_schema` enum over the library |
| "every load lands on a rung" | builder emits legal rungs; validator rejects |
| "these four are not to be prescribed" | excluded movements never enter the candidate list |
| "six days, Push/Pull/Legs ×2" | the skeleton, built by code |
| "5 exercises weekday, 8 Saturday" | slot count, built by code |
| "never place leg_press first" | slot ordering, built by code |
| "at most 2-3 new movements a week" | a **counter**, handed over as a fact |
| "at most one probe a week" | a counter |
| "anchors hold 3-4 weeks" | anchors carried forward by code |
| "prefer a movement not done in 2-3 weeks" | candidates ranked by staleness before the model sees them |
| the Plan JSON shape | constrained decoding |

What stays with the model, because it is judgment and nothing else can do it:

- whether a load advances, holds, or comes down — reps against target, modified by
  self-report, gated on two consecutive exposures;
- reading pain out of free text (`"Ankle of one leg and the base of another hurting"`);
- which candidate fills a rotation slot, given staleness and the job of the slot;
- the prose, in agent 2.

### The rep-target bug is fixed structurally, not by a rule

Week 5 day 3 prescribed `12-15` on a `leg_press` loaded to be heavy. He stayed inside
the range and his legs hurt, so nothing in the log reads as a failure.

Adding "pair the rep target with the load's intent" to the rules asks the model to
remember to apply a rule — the exact failure shape already rejected for week-level
rules. Instead: **code tags every slot with an intent and hands over the rep band that
intent implies.**

```
   slot intent      rep band     assigned by
   ───────────────  ───────────  ────────────────────────
   anchor/heavy      6-10        code, from slot position
   accessory/mod    10-12        code
   isolation/light  12-15        code
```

The model chooses the movement and the load. It is never asked to make the pairing, so
it cannot get it wrong, and the validator can now check rep range against intent
mechanically — which it cannot do today.

---

## 7. The store

Postgres is authoritative (ruled 2026-09-01); the app's bundled copy is downstream, and
that is safe because `movements` and `implements` change **additively only** — rows are
appended, never rewritten, so a stale app bundle can be *missing* something new but
never *wrong* about something old. Enforce it: no `UPDATE` on those two tables.

```
   person                          one row, profile kept whole as jsonb
   movements ──[]── implements     72 rows, 9 rows. Both append-only, seeded once
   weeks     (week, kind, source, doc jsonb)    every plan and every log, verbatim
   week_digests   one row per movement per week, written once at ingest
   rules          versioned rows — assembled server-side, never fetched
```

**Amended 2026-09-07.** This section originally named ten tables and drew plans,
plan_slots, logs and log_sets separately. The store was cut to six before it was
ever applied; the argument is in `../../workouter/docs/decisions.md` (2026-09-07)
and the short form is that shredding a document nothing queries across the grain
bought nothing at 122 logged rows. The "five to seven tables" line above was
right; the list below it was not.

| table | why it exists |
|---|---|
| `movements` | seeded, append-only. Absorbs `gym-profile.movements` as a `text[]` — one file modelled as two was a known defect |
| `implements` | rungs, basis, beyondStep, inverted. Append-only. Nine rows, but `rungs` is validated against on every prescribed load |
| `person` | one row, the profile kept whole. Its shape is still moving; extracting a column is a claim that it is not |
| `weeks` | **what was prescribed and what happened**, as the documents they already are. `source` separates `migrated` from `generated`, which is the whole of milestone 1 |
| `week_digests` | the growth cap, and more importantly the provenance of a judgement: `drop_class` and `rep_slope` are the classifier's output, frozen with a `digest_version` |
| `rules` | versioned rule rows, assembled server-side and sent whole |
| `issues` | resolved pain state. The one table that cannot be derived. **Deferred, see §9** |
| `ladder_state` | **deferred.** A fold over history, and unfillable until the app exports the effective implement — 107 of 122 logged rows do not say what their number means |
| `bodyweight_log` | **deferred** until `setWeekMeta` has a caller. It has never had one |
| `movement_lineage` | **dropped.** The six orphaned patternIds are dropped at seed and named in `dbseed`'s report instead |

---

## 8. Ingest — distillation happens on the write, not the read

The pattern, borrowed from the memory-engine literature and confirmed by measurement:
**distil once at write time, keep provenance, cap what gets promoted.** Read-time
summarisation pays a model on every request and cannot be indexed.

When a log lands, code (no model) computes:

1. **The week digest** per movement — carried load, reps, difficulty, note, prescribed-if-different.
2. **The load-drop classification.** Ruled 2026-09-01: what separates the three cases is
   the note, not the number.

```
   load came down
        │
        ├── a body part is named ──────────► pain override (rule 4)
        │                                    scoped to the BODY PART, crosses movements
        │
        ├── he says "hold" ────────────────► consolidate at this rung
        │
        └── nothing said ─────────────────► consolidate  (silence is legal input;
                                             the design does not get to demand a reason)
```

   Consolidation exits through rule 3 — logged at that load, reps in range, not rated
   hard, twice → advance. No new rule and no parked load.

3. **Slope, not just the drop.** 15/12/10 is ordinary fatigue inside a correct
   prescription; 15/8/5 is a collapse. This is why `completed: false` has to be
   reachable in the app — see §10.

Pain resolution — turning prose into a typed row — is the one ingest step that needs a
model, and it is deferred (§9).

---

## 9. Issues — deferred, and one thing to get right when it lands

**Parked at his request, 2026-09-02, until week 6 is trained.** Nothing touches
`user-profile.json` or the pain entries. The rest of the schema proceeds; `issues` slots
in later without a rewrite as long as the space is left for it.

Two things to settle when it is unparked:

**The `clearsWhen` deadlock.** The live entry clears only when the same movement is
logged twice *at the same or higher load*. But while the issue is live, rule 4 forbids
increasing the load — so if the weight comes down at all, the exit condition can never
fire, and the flag is what stops the weight going back up. That parks the load
indefinitely: the `kneeSensitive` boolean arriving through a clearing condition instead
of a flag. Proposed wording: **pain-free at reps-in-range at whatever load he is on, or
his say-so.** The shoulder entry has the identical line.

**An issue may never clear, and the schema must not assume it will.** The whole
`clearsWhen` doctrine exists to stop the coach inferring a permanent property from a
dated report, and that is correct. But a genuinely standing restriction — entered
deliberately by the person, on external advice — is a different object, and the 2026-08-06
ruling does not forbid it. It forbids *inferring* one. So:

```
   report       dated, has a clearing condition, dies when it clears.
                Written by the coach from a log. Never permanent.

   restriction  declared by the person. No clearing condition required.
                Never inferred, never written by the coach, removable only
                by the person.
```

   Keeping these as two shapes rather than one nullable field is what stops the coach
   ever manufacturing a permanent limit, while leaving room for a real one.

**A recurrence is not a new issue.** The shoulder cleared and came back at a higher
pressing load. That wants validity intervals on the entry — cleared-then-reopened, with
both intervals kept — not a boolean and not a delete.

---

## 10. Retrieval: no tools in milestone 1

The measurement settles it. The **entire** projected library is 1,221 tokens and **all
nine** ladders are 497. There is nothing worth retrieving — the whole world costs less
than the `## Progression` section.

Against that, a tool round trip pays a **second full admission** of the prompt (caching
does not help at the gate, §1.2), and adds tool-omission — where the rule that would
have caught an error was never in context, silently and unreproducibly — plus
run-to-run inconsistency and an unbounded transcript.

**Ruling: build the retrieval functions, do not expose them to the model.** The context
builder needs `history(movement, n)`, `ladder(implement)` and `candidates(day)` as Go
functions regardless. The seam exists; the model does not get it in milestone 1. If a
request later grows past its ceiling, the seam is already there.

---

## 11. RULES_OF_CREATION — written 2026-09-07

**DONE.** `workouter-api/RULES_OF_CREATION.md` is **1,087 tokens** against the 1,400
ceiling, and `go run ./cmd/budget` exits 0. The per-section table below was
`bytes/4 × 1.177`; it has since been re-measured with `internal/tokens` — the real
figures are Progression **885**, Read-before-generating **372**, Variety **295**,
Workflow **238**, What-may-be-prescribed **185**, Output **157**, Never **137**, plus an
unlisted **116** of preamble. `go run ./cmd/sections <file.md>` prints them, and printing
them is now preferred to quoting them. What actually happened, including the rule that
was lost rather than relocated (rule 5, `performedOrder`) and the authority ruling that
closed item 12, is in the three 2026-09-07 entries in `../../workouter/docs/decisions.md`.

The section below is what was planned, kept because the plan held.

## 11 (as planned). RULES_OF_CREATION — written last, and now next

**Amended 2026-09-07.** It was written last because it could not be written before the
things that shrink it existed. Those things now exist — the store selects, the budget
asserts, `internal/validate` enforces — so "last" has arrived, and Phase 4 is the only
item standing between agent 1 and a legal request. Everything else fits: the other five
blocks total 4,099 against 5,500, which leaves 1,401 against a rules ceiling of 1,400.

**It is a separate document for a different reader, not a compression of `SKILL.md`.**
Two reasons, and neither is length:

1. **The working process is not disturbed.** `SKILL.md` is the skill that runs today and
   it produces plans safely: its reader can fetch what it needs mid-task and pays no
   admission gate for doing so. It is never edited, and nothing about Phase 4 is allowed
   to destabilise it. **Read that as a statement about recourse, not about substrates.**
   The filesystem is the thing this project moved off, deliberately — files cannot be
   selected from, cannot be counted, carry no derived state, and are re-derived on every
   read and so mis-derived. The store is the upgrade: it is why `person` can fall
   1,892 → 722 with a reason per dropped key, why exposure-to-exposure comparison is
   correct rather than invisible, and why the numbers in this document are measured
   instead of remembered.
2. **The store carries the facts, so the rules carry only judgment.** The context builder
   has already answered — from the DB, server-side, before the prompt is assembled —
   every question the rules would otherwise have to teach the model to ask. `person` fell
   1,892 → 722 by selecting with a reason in the code for each dropped key; the library
   arrives filtered to 68, which turns "do not prescribe these four" into a guarantee
   rather than an instruction. That is what makes 1,400 reachable.

So it is **written fresh.** `SKILL.md`'s 2,385 tokens are a measurement of what the same
judgment costs a reader that fetches, not a source text to trim, and the two documents
need different structures: `## Read before generating` has no counterpart at all, because
its entire subject is an act the new reader cannot perform. **The reader has no
filesystem, no tools, and no way to ask a follow-up question** — ruled 2026-09-02, and the
ruling stands: the whole projected library is 1,221 tokens and all nine ladders 497, so
there is nothing worth retrieving and a round trip pays a second full admission.

1,400 is a **ceiling, not a target**. If the judgment fits in less, the remainder is
headroom for the schema — which still has to land somewhere and should not land here.

What it contains: `## Progression` essentially whole (the judgment), the slot/intent
framing, and the tool contract if one ever appears.

What leaves, and where it goes — **the token column below is `bytes/4 × 1.177` and is
therefore inflated. Re-measure each section with `internal/tokens` before cutting against
it:**

| section | tok | destination |
|---|---|---|
| Read before generating | 432 | deleted — file-pointing at a reader with no files and no tools; the contents arrive as the `person`, `library` and `ladders` blocks instead |
| What may be prescribed | 226 | candidate filtering, in code |
| Output | 189 | strict `json_schema` — **and it must actually arrive.** The first generated week reasoned *"Use schema unknown but likely like…"* and emitted `targetSets: 0` on all thirty slots. `references/schema.md` is pointed at and never delivered. Deliver it in the `task` block (budgeted 500, costing 68), not in `rules` |
| Never | 171 | validator — `internal/validate` exists as of 2026-09-07, so this destination is real rather than planned |
| Variety and ordering | 370 | mostly counters; the ordering rule moves to agent 2 |
| Workflow | 266 | phase is a counter |

**One risk, recorded and not yet retired:** the justification prose in `## Progression`
may be exactly what a small model leans on, at ~30% confidence, unmeasured. Now that
calls run from the Mac, this is answerable rather than arguable — two variants, lean and
justified, same day, N samples, judged by the validator and by him. Do not cut reasoning
to save tokens before measuring whether the reasoning is load-bearing.

---

## 12. Frontend — what the backend now needs

Three of these were filed as small independent items. They are not: **the ingest
classifier reads the note, so the note input is infrastructure.**

| item | why it is now required | where |
|---|---|---|
| **Day-level `notes`** | the load-drop classifier keys on the note. Without it, every drop classifies as "nothing said" | `LogDay` gains `notes`; week-level `generalNotes` retires |
| **Export the *effective* implement** | 107 of 122 logged rows do not say what implement their number means (weeks 1-5, measured by `dbseed` 2026-09-07; the older "62 of 74" was weeks 1-3). The rung check needs it | `buildLogJson` resolves the fallback the Hero card already computes (`hero-card.tsx:68`). Same for `romVariant` |
| **`completed: false` must be reachable** | "could not complete" is what makes a collapse legible. **Unverified whether any UI path writes it** — check before designing | schema already carries the field |
| **Unplanned exercise + `unplanned: true`** | a guessed target in the same field as a prescribed one means the generator reads a guess as a prescription | picker from the library, recommended values from his own last logged numbers |
| **`bodyweightKg` input** | `setWeekMeta` is implemented with zero callers; the weight-trend rule has never had data | his call: one number on the export screen, or drop the rule |

Independent of the backend, unchanged in priority: the four FE items from 2026-08-11,
empty-state copy, unmemoised week walks, history-screen feedback.

---

## 13. Running order

**Phase 0 — three measurements. Cheap, on the Mac, no DB.** All three gate the rest.

1. What does reasoning actually cost? One call, `max_completion_tokens` high, trivial
   prompt, read `completion_tokens` back at low and at medium effort. **This sets the
   reserve, which sets every budget in §5.**
2. `usage.prompt_tokens_details.cached_tokens` on the second call of a run.
3. One strict `json_schema` call, to see constrained decoding behave on a real schema.

**Phase 1 — `git init`, then schema and migration.** Absorb the `gym-profile.movements`
merge and the lineage map at migration, not after. Leave the space for `issues`.

**Phase 2 — ingest.** Week digests, load-drop classifier, ladder state. No model.

**Phase 3 — context builder,** with the §5 budget asserted per block and a loud failure.

**Phase 4 — `RULES_OF_CREATION.md`,** written to the budget that is left. **As of
2026-09-07 this is next and it is the only blocker.**

**Phase 5 — generate a day, then a week.** Two agents, validator between them.

**Phase 6 — the validator as queries over the store,** rather than heuristics over a plan.
**Built 2026-09-07, out of order and deliberately:** it depends only on the store, not on
`RULES_OF_CREATION.md` and not on the skeleton, and six weeks of ground truth were never
going to be cheaper to calibrate against. Weeks 3-6 pass clean.

**In parallel, independent:** the §12 frontend work.

Phases 1-5 before 6 deliberately: the validator's weakest assumptions are all
assumptions about state only the DB holds, and a green validator answers "legal", not
"as good as the week he trained".

---

## 14. Open

- **Reasoning cost is unmeasured**, and it is the single largest number in the design.
  Phase 0.1 exists for it.
- **Lean vs justified rules** — measure, do not rule (§11).
- **Snapping.** If the model asks for 32.5 on a stack that goes in 5s: snap or reject?
  Snapping *toward the last logged load* is probably right, and is a decision, not a
  default. Unsettled.
- **Everything in §9**, parked until week 6 is trained.
- **Silent-drop evidence per implement** — deliberately not built. n is far too small at
  seven weeks. Record the events, act on nothing. Refining a ladder later means
  *inserting* a rung, which stays inside the additive-only rule.

---

## 15. What would make this document wrong

- Reasoning turns out to cost 4,000+ tokens even at low effort. Then agent 1 goes back
  to day-scoped and week-at-once dies again.
- The lean rules measurably produce worse weeks than the justified ones. Then §6's
  boundary moves back toward the model and the budgets in §5 all rise.
- Admission turns out to be cache-aware after all. Then the static block stops mattering
  and most of §5 relaxes.

All three are measurements, and two of them are Phase 0.
