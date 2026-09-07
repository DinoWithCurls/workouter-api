# What actually goes on the wire, and why most of it shouldn't


> **SUPERSEDED 2026-09-02 by `generation-design.md`.** Every number below is bytes/4.
> The static/dynamic framing and the Option A / Option B argument survive — Option B is
> now the design. The `romVariants` / `defaultRomVariant` projection bug raised in the
> appendix is tracked in `../../workouter/review_doc.md`. Kept as the record of the
> argument. Do not plan from it.
> 
> **Amended 2026-09-07:** every token figure in this file is `bytes/4` or
> `bytes/4 × 1.177`, and **both are retired.** `internal/tokens` counts o200k_base
> exactly (local and Groq differ by a constant 71). Read this file for *why*,
> never for a number.

**Status:** design note for discussion. Nothing here is built.
**Date:** 2026-08-30
**Measured with:** `go run ./cmd/measure`, six plans and five logs on disk.

> **Superseded in part, 2026-08-31.** Every token figure below is bytes/4. The real
> count came back from Groq: the trimmed week-7 request is **9,591 tokens**, not 8,146
> — the heuristic runs **18% optimistic** (ratio **1.177**). Multiply anything here by
> that. The *ratios between blocks* still hold, which is what the document is actually
> about. The free-tier ceiling is also not a per-request prompt limit: admission is
> checked on `prompt + max_completion_tokens`, and the 8,000 is per **minute** against
> a 200,000/day budget. See `../../workouter/docs/decisions.md`, entry *2026-08-31*.

---

## The problem in one line

A generation request currently costs **8,146 estimated tokens** against a free-tier
ceiling of **8,000 per request**. We are over, and the two blocks nobody has touched
are the two largest after history.

## Background, for someone coming to this cold

A personal workout tracker. A **Plan** (JSON) is generated for a week; the person
trains it and the app exports a **Log** (JSON). Today the plan is written by Claude
reading a skill directory. The open question — milestone 1 — is whether a *small,
non-Claude* model, constrained to the same schema, can produce a week as good as
the one actually trained. Everything else in the design is plumbing that is
worthless if the answer is no.

Four files are the inputs, all outside the API repo:

| file | what it is |
|---|---|
| `SKILL.md` | the rules: how to progress a load, how to read pain, ordering |
| `user-profile.json` | the person: goals, split, injuries, exclusions |
| `movement-library.json` | 72 movements — the closed set of valid `patternId`s |
| `gym-profile.json` | how each movement can be loaded, and the rung ladders |

---

## 1. How it works today

**There are two consumers of the same four files, and only one of them has a
filesystem.**

**Claude (the skill).** Access by reference. `SKILL.md` names the files; Claude opens
them at read time, at full fidelity. Selection is Claude's judgment, made per week.
This is what writes the plans today.

**The API (a small model).** Access by value. No filesystem — everything must be
serialized into one request, and whatever isn't in it does not exist.

The consequence, and the thing this document is really about:

> `SKILL.md` is written as a file-access protocol and is shipped **verbatim** to the
> consumer that has no files.

### The six blocks

`prompt.Build` assembles this. Measured, week 7 request:

| block | source | treatment today | bytes | ~tokens |
|---|---|---|---|---|
| rules | `SKILL.md` | **raw dump** | 9,883 | 2,471 |
| person | `user-profile.json` | **raw dump** | 8,155 | 2,039 |
| library | `movement-library.json` + gym movement map | projected | 4,149 | 1,038 |
| ladders | `gym-profile.json` implements | rendered | 1,719 | 430 |
| history | plans + logs | digested per-movement | 8,576 | 2,144 |
| task | generated | — | 93 | 24 |
| | | | **32,587** | **8,146** |

Untrimmed, the same request is 16,749.

**Four of six blocks have a transform. Two do not.** `ProjectLibrary` exists because
someone asked *"what can the generator act on?"* and dropped the rest — it took the
library from 9,641 tokens to 1,038, by dropping `cues` (19,420 bytes), `spotIt`
(7,707) and `youtube` (5,076), all of which the app renders from its own bundled
copy. That question has never been asked of `rules` or `person`.

> **Caveat on every number here:** `~tokens` is bytes/4, not a tokenizer. It ranks
> blocks and catches order-of-magnitude mistakes. It runs *optimistic* on dense JSON,
> and two of these blocks are JSON — so the true figure is likely higher than 8,146,
> not lower. This only settles with a real tokenizer or a first `usage.prompt_tokens`.

---

## 2. The static / dynamic split

This is the framing that reframes the whole problem.

**Only two things change from week to week:** the person's open issues (what hurts,
reported by them, with a stated way out) and the training history. Everything else —
the rules, the movement library, the loading ladders, the goals, the split, the
session budget, the exclusions — is **identical in week 4 and week 40**.

Measured against the table above:

| | ~tokens | share |
|---|---|---|
| **Dynamic** — `openIssues` (~781) + history (2,144) | **~2,925** | 36% |
| **Static** — everything else | **~5,221** | **64%** |

**Roughly two-thirds of every request is content that never changes.** We are paying
for it on every generation, and we are over a hard ceiling because of it.

---

## 3. Two ways to respond, and they are not the same size

### Option A — project the two untransformed blocks

Apply the `ProjectLibrary` question to `rules` and `person`. Cut only content that is
**addressed to a different reader** — the file's maintainer, or a reader with a
filesystem:

- **In `user-profile.json`:** `openIssuesNote` (a spec for how to *write* an issue
  entry), `retiredIssues` (a changelog explaining a deleted boolean), `note`,
  `inventoryStatus`. ~1,985 bytes / ~496 tokens, none of it addressed to the thing
  generating a week.
- **In `SKILL.md`:** the `## Read before generating` section, 1,470 bytes, which
  points at four files by path. The model has no filesystem and their contents are
  already in the request as separate blocks.

  One catch worth knowing: that section is not purely dead — four real rules are
  embedded in the file-pointing prose (never invent a `patternId`; every load lands
  on a rung; `assist_stack` is inverted; don't restate cue-level technique). **Three
  of the four are already stated in the `ladders` block of the same request.** So
  this is not only file-pointing waste, it is cross-block duplication.

**Lands around 7,380 tokens.** Under the ceiling, with no judgment call — nothing cut
that any model could have acted on.

**What Option A does not do:** it leaves the 64% static share essentially intact. It
gets us legal; it does not address the thing the static/dynamic split exposes.

### Option B — stop sending static constraints as instructions at all

The stronger reading. A large share of what the static blocks contain is not
judgment — it is **rules that code can enforce, being sent as prose and hoped for**:

| currently sent as an instruction | could instead be |
|---|---|
| "never invent a `patternId`" | reject any id not in the library |
| "every load must land on a rung" | snap or reject against the ladder |
| "these four movements are not to be prescribed" | a blocklist check |
| "six days, Push/Pull/Legs ×2" | a structural check |
| "5 exercises on a weekday, 7–8 Saturday" | a count check |
| "never place `leg_press` first" | an ordering check |
| "at most one unverified movement per week" | a history check |

None of these need a model. Each is currently costing prompt tokens **and** relying
on compliance we cannot verify.

The move: **delete them from the prompt, enforce them in the validator.** The prompt
shrinks and the guarantee gets *stronger*, because a check is a guarantee and an
instruction is a hope.

What genuinely cannot move, because it is judgment:

- Reading pain out of free text — *"Ankle of one leg and the base of another hurting"*
  is a pain report and no rule matches it.
- Whether a load advances, holds, or is cut — reps against target, modified by
  self-report, gated on two consecutive exposures.
- Which accessory rotates in this week, and why.

That is a much smaller prompt: the rules that are *reasoning*, the person's live
issues, and the history. A rough shape is 3–4k, though that needs building to know.

---

## 4. Why one request at all? And what about memory?

Everything above assumes a single stateless call carrying the whole world. That
assumption has never been examined, and it is doing a lot of work.

### The two hops are different, and only one is solved

There are two places data moves, and it is easy to conflate them:

| hop | state | status |
|---|---|---|
| app → API | **stateful.** DB holds profile + history keyed by device ID | **solved** 2026-08-09 (Route B). A request does not carry them, so week 40 costs what week 4 costs. |
| API → model | **stateless.** The model has no filesystem and no DB | **unsolved.** This is the 8,146. |

Route B's ruling is sound and does nothing for this problem. Server-side memory
removes weight from the first hop; the second hop still has to serialize everything
the model needs into a prompt, every time.

### The constraint is TPM, not per-request — and that matters

The free tier limit is **8,000 tokens per minute**, described in our notes as
"per-request-fatal". Both readings are true and they have different escapes:

- If the problem were a **per-request ceiling**, splitting one 8k call into three 3k
  calls would solve it outright.
- Because it is a **per-minute budget**, splitting alone does not — three 3k calls
  inside one minute is still 9k.

But: **this is a button pressed once a week.** The latency budget is enormous and
completely unexploited. Three calls spread over three minutes is legal, and nobody
notices. We have been optimizing a batch job against an interactive-latency
assumption nobody made on purpose.

### What decomposition would actually buy

Generating **day by day** rather than week-at-once changes what each call needs:

- A push day does not need the leg movements. The library block is filtered to
  plausible candidates for that day — roughly a third.
- History filters to the movements in play that day.
- The rules that apply are a subset; ordering and budget are per-day anyway.

Each call becomes small by construction rather than by trimming. The cost is
coherence: the week is a unit — two exposures per muscle, heavy/light pull days,
accessory rotation across the week — and six independent calls do not see each
other. That is fixable (pass the days already written as context, or let code own
the week-level structure and the model own only the day) but it is a real design
question, not a free win.

### "Memory" is three different questions

Worth separating, because they have different answers:

1. **Does the API remember the person?** Yes — Route B, DB keyed on device ID.
   Settled.
2. **Does the model remember across calls?** No, and mostly it cannot. Most hosted
   APIs are stateless; a multi-turn conversation re-sends the whole transcript, so
   "memory" there costs the same tokens rather than saving them. **Prompt caching, if
   the provider offers it, is the exception worth checking** — the static 64% is
   exactly the shape caching is designed for. Whether the free tier offers it, and
   whether cached tokens still count against TPM, is unknown and worth ten minutes of
   reading before any of this is built.
3. **Does the *generator* remember what it last prescribed?** This is the real one,
   and it is a known open defect. The skill sees one week at a time, so accessory
   rotation *oscillates* between two sets rather than rotating — it has no record of
   what it chose last time. The digest partially answers this by carrying per-movement
   history, but "what was prescribed and why" is not the same as "what was logged".

### And the assumption under all of it

The 8,000-token ceiling is not a law of the problem. It is downstream of one product
decision — **no card, so free tier**. That decision is worth keeping, and it should
be held deliberately rather than treated as physics. If it ever changes, most of this
document evaporates, and the reason to do Option B stops being cost and becomes
correctness — which is the better reason anyway.

## 5. What Option B costs, honestly

**It changes what milestone 1 is asking.** If code enforces the split, the budget,
the ordering and the loading, then the model is no longer "writing a week" — it is
filling slots and making a handful of judgment calls. The question stops being *can a
small model write a plan* and becomes *can a small model make the ten or so
progression decisions in a plan*. That is a narrower question, and it is more likely
to get a yes.

Whether that is a retreat or the correct scoping is the thing to argue about. The
case for it: nobody wants a model exercising discretion over whether 32.5kg exists on
a pin stack. The case against: constraints in the prompt and constraints in the
validator are not equivalent — a model that *understands* the ladder proposes better
loads than one that gets corrected afterwards.

**Snapping is not free either.** If the model asks for 32.5 on a stack that goes in
5s, is that 30 or 35? Silently rounding changes the model's intent in an unrecorded
way. Rejecting and retrying is honest but costs a call. Snapping *toward the last
logged load* is probably right, and is a decision, not a default.

---

## 6. Adjacent finding: six orphaned movement ids

Not a prompt-composition issue, but it is in the same request and it is costing
tokens today.

The history block carries 46 movements. **Six of their ids do not exist in the
library:**

```
chest_press_machine   dumbbell_romanian_deadlift   hip_adductor_abductor
incline_walk_cycle    leg_curl                     single_arm_dumbbell_row
```

They render as `chest_press_machine (chest_press_machine)` — no display name, because
there is nothing to look up. This is known lineage drift: the library got *more
precise* over time (`leg_curl` → `seated_leg_curl`, `hip_adductor_abductor` →
`hip_abduction` + `hip_adduction`). But the effect is that real training data sits
under names the model cannot connect to their successors — so a movement with
history looks like a movement without one, **exactly where the progression rules
need it most**. A lineage map fixes the severed history and shrinks the block.

---

## 7. Decisions needed

1. **Option A, Option B, or A-then-B?** A is a few hours and gets us legal. B is a
   redesign of what the model is for.
2. **Does the validator exist before or after this?** Option B is not really possible
   without it — "enforce in code" presumes the code. A checker for a candidate week
   is already the top open item and is currently unbuilt; milestone 1 has no bar to
   measure against without one.
3. **One call or several?** Week-at-once, or day-by-day spread across minutes. This
   is the decision that makes the token budget stop mattering, and it costs
   week-level coherence unless code owns the week's structure.
4. **Does the provider offer prompt caching, and do cached tokens count against
   TPM?** Unknown, unchecked, and it bears directly on whether the static 64% is a
   problem at all.
5. **On a load the ladder rejects: snap, or reject and retry?** And if snap, in which
   direction.
6. **How far into `SKILL.md`'s reasoning are we willing to cut?** Recommendation:
   not at all, for now. The prose in `## Progression` (3,645 bytes) is
   disproportionately *justification*, and justification is exactly the scaffolding a
   small model may be leaning on. Confidence for the target model is ~30% and
   unmeasured. Cutting reasoning to save tokens, before measuring whether the
   reasoning is load-bearing, is the one move here that could quietly fail.

---

## Appendix: where the bytes are

**`SKILL.md`, by section**

| bytes | section |
|---|---|
| 3,645 | `## Progression` |
| 1,470 | `## Read before generating` |
| 1,259 | `## Variety and ordering` |
| 906 | `## Workflow` |
| 770 | `## What may be prescribed` |
| 645 | `## Output` |
| 584 | `## Never` |
| 544 | header + rule |

**`user-profile.json`, by key** (compact JSON bytes)

| bytes | key | |
|---|---|---|
| 3,123 | `openIssues` | **dynamic** |
| 971 | `openIssuesNote` | editorial |
| 707 | `excludedMovements` | static |
| 531 | `retiredIssues` | editorial |
| 418 | `schedule` | static |
| 363 | `ruledOutEquipment` | static |
| 362 | `availability` | static |
| 264 | `inventoryStatus` | editorial |
| 219 | `note` | editorial |
| 174 | `deferredInPractice` | static |
| 121 | `body` | static |
| 105 | `goals` | static |

**`movement-library.json`, by field across all 72 patterns**

| bytes | field | |
|---|---|---|
| 19,420 | `cues` | dropped by projection — app renders these |
| 7,707 | `spotIt` | dropped |
| 5,076 | `youtube` | dropped |
| 1,179 | `name` | kept |
| 1,161 | `id` | kept |
| 581 | `romVariants` | **dropped — probably unintentionally** |
| 513 | `muscle` | kept |
| 18 | `defaultRomVariant` | **dropped — probably unintentionally** |

The last two are worth a look. The Log schema carries `romVariant`, so the generator
currently cannot prescribe a variant it will later be told about.
