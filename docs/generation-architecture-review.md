# Review: "Generation Architecture — Persistent Context for GPT-OSS-120B"


> **SUPERSEDED 2026-09-02 by `generation-design.md`.** Every ruling this review produced
> now lives in `../../workouter/docs/decisions.md`, and every token figure here is
> bytes/4 and runs 18% low. Its §5 principle — *retrieve data, send rules whole* —
> survives and is carried forward. Kept as the record of the argument. Do not plan from it.
> 
> **Amended 2026-09-07:** every token figure in this file is `bytes/4` or
> `bytes/4 × 1.177`, and **both are retired.** `internal/tokens` counts o200k_base
> exactly (local and Groq differ by a constant 71). Read this file for *why*,
> never for a number.

**Status:** response to the architecture note, for discussion. Nothing built.
**Date:** 2026-08-30
**Companion:** `prompt-composition.md` (measurements and the block-level breakdown)

> **Two corrections, 2026-08-31, both from measurement:**
>
> 1. **§1's retirement of prompt caching is right for the wrong scope.** Groq caches
>    prefixes automatically on `gpt-oss-120b` (2h TTL, 50% off) and **cached tokens do
>    not count towards rate limits**. A once-a-week job does have a cold cache — that
>    part stands. But every turn *after the first in a run* is a hot prefix, which is
>    precisely the multi-turn case. The token argument against tool-based retrieval
>    does not survive this.
> 2. **§3.3's six orphaned `patternId`s are confined to weeks 1–2**, and library ↔
>    `gym-profile.movements` are now aligned in both directions. Lineage is a migration
>    decision and insurance against the next rename, not a live defect.
>
> Every token figure in this document is bytes/4 and runs 18% low; the measured
> trimmed request is 9,591. Full detail in `context-management.md` and in
> `../../workouter/docs/decisions.md`, entry *2026-08-31*.

---

## Summary

The note is right about the shape of the answer and wrong about the order of
operations, and the ordering error is the expensive one. Three things:

1. **Agreed:** structured retrieval over vector RAG; validator as the authority;
   model for judgment, code for invariants.
2. **Better than our own note:** the prompt-caching analysis. Correct, and it kills an
   option we had open.
3. **The disagreement:** Postgres does not reduce the model-facing prompt, and putting
   it at step 2 inverts the milestone it is meant to serve.

There is also a body of already-settled context the note could not have known about,
some of which it re-derives and one part of which it contradicts. That is in §3.

---

## 1. Where the note is right, including against us

**Structured retrieval, not embeddings.** §4 is the strongest section. "Retrieve the
last three exposures of this movement" is a `WHERE` clause. Nothing in the core data
model is a similarity problem, and starting with a vector store would have been
solving a problem we do not have.

**Prompt caching is not the architecture — and the reason given is better than ours.**
Our note flagged caching as promising because a large static prefix is exactly its
shape. The response points out that cache lifetimes are short and this workload runs
**once a week**, so the cache is cold every single time. That is correct and it
retires the idea for the weekly path. It may still matter for the *retry* path, where
two calls land minutes apart — worth one measurement, not a design.

**"The model proposes, the validator is authoritative."** Agreed without reservation.
This is also the existing top open item, so the note and the queue agree on step 1.

---

## 2. The disagreement: Postgres is not a prompt-size fix

§2 frames persistent memory as the answer to prompt size. The win it actually
describes is the **context builder**, not the database.

There are two hops, and they have different problems:

| hop | state | what fixes it |
|---|---|---|
| app → API | stateful | a database |
| API → model | **stateless, always** | selecting less, and sending it |

The model has no filesystem and no connection to Postgres. Whatever it needs must be
serialized into the prompt, whether that prompt was assembled from files, structs, or
SQL rows. **Swapping the storage layer under the context builder changes nothing about
what the context builder emits.**

Which matters because the data is already loaded into typed structs today —
`internal/load` reads the four files, `internal/digest` compacts history per movement.
A builder that selects *"the ladders for these implements, the history for these
movements, this day's candidates"* can be written against those structs now, with zero
infrastructure. Postgres is needed for durable multi-device state. That is a real
need. It is not this one.

**The cost of conflating them is sequencing.** §9 puts a database at step 2 and the
first model call at step 5. Milestone 1 was scoped in the opposite direction on
purpose: *no key, no network, no DB*, because it answers the question that can sink
the whole design. Building storage before asking whether the model can do the job at
all is precisely the ordering the milestone exists to prevent.

---

## 3. Context the note could not have had

Not criticism — this is project history that is not in either document, and three
pieces of it bear directly on the proposal.

### 3.1 Route B is already closed, and it says what §2–§3 say

Decided **2026-08-09**: the DB holds profile and history keyed by **device ID**;
requests do not carry them, so a generation request costs the same in week 40 as in
week 4. Four endpoints, `PUT` on a week so amending works, `libraryVersion` as the one
guard, prompt and digest server-side.

So the persistent-store proposal is not new — it is a settled decision being
re-derived and attached to a different problem than the one it solved.

### 3.2 Route A is closed too, and the note contradicts it

Decided **2026-08-09**: three config layers, not four. **The global movement library
and the global loading defaults are bundled into the app and build-gated.** Only the
person — profile plus history — travels over the wire.

§3 of the note lists the movement library and loading ladders as Postgres tables. That
is a second authoritative copy of data that is deliberately bundled, and it
reintroduces exactly the drift the app's `sync-skill-data` script exists to prevent —
which is not hypothetical here; it is why that script was written.

The library can live in Postgres *for the server's own use*, but then the ruling needs
amending explicitly and a version guard needs to be the thing that keeps the app's
bundled copy and the server's copy honest. That is a decision, not an implementation
detail.

**Also falls out of Route A, and still not done:** `gym-profile.json`'s `movements` map
belongs inside the movement library. Any schema work should absorb that rather than
model two files.

### 3.3 Six `patternId`s in the history do not exist in the library

Measured, today:

```
chest_press_machine   dumbbell_romanian_deadlift   hip_adductor_abductor
incline_walk_cycle    leg_curl                     single_arm_dumbbell_row
```

This is lineage drift, and it is benign in intent — the library got *more precise*
(`leg_curl` → `seated_leg_curl`, `hip_adductor_abductor` → `hip_abduction` +
`hip_adduction`). The effect is that real training data sits under names nothing can
join to their successors, so **a movement with history looks like a movement without
one, exactly where the progression rules need it most.**

A schema keyed on `patternId` inherits this permanently. Migration is the moment it
gets fixed or petrified; a lineage table costs almost nothing if it goes in at the
start and is painful to retrofit.

### 3.4 Three smaller facts that change the risk picture

- **`SKILL.md` is dual-use.** It is not only an input to the API — it is the installed
  skill that Claude reads to write the plan today. It cannot be restructured purely
  for the API's convenience without changing the thing that currently works.
- **Paste-import already exists as a fallback.** The app can import a plan JSON by
  paste, and the ruling is that this stays. So the API is an *upgrade path*, not a
  dependency — if the model question comes back "no", nothing the person relies on
  breaks. This should make us more willing to test cheaply and early, not less.
- **The history block is already digested.** All five logged weeks compact to ~2,144
  tokens, against ~1.7–2.2k **per week** raw. §5's "recent history for movements in
  play" describes something already built and measured.

---

## 4. A gap in the validator's invariant list

§6 lists six invariants. All six are structural — id exists, load on a ladder,
exclusions absent, counts, ordering, exposures. Those are correct and they are the
easy half.

**The two rules that actually caused this system's design are missing, and neither is
mechanically checkable as stated:**

- **Two-exposure gating.** A load may not be reduced off a single bad session; a
  reduction requires the same movement underperforming in two consecutive exposures.
  Checkable — but only against resolved history, and only if "underperforming" has a
  definition the validator owns rather than infers.
- **The pain override.** A pain report suppresses an increase immediately, without
  waiting for a pattern. It arrives as `difficulty` plus **free text**: *"Ankle of one
  leg and the base of another hurting"* is a pain report, and no keyword list gets that
  right.

The second one is the interesting problem in this whole project. A validator cannot
read it, so pain state has to be **resolved once at ingest and stored** — which puts a
judgment call inside the data layer, and means something has to make that call
(a model pass, or the person confirming). It also needs the clearing rule, or one
ankle comment parks a load forever.

This is the single strongest argument for the persistent store, and the note does not
make it: **Postgres is where resolved pain state lives.** Not prompt size — that.

---

## 5. Two things that need costing, not asserting

**Retry fights the rate limit.** §9.6 says "validate and retry/repair where
appropriate". If one generation is ~8k and the limit is 8,000 tokens **per minute**,
the second attempt cannot happen in the same minute. Two attempts is two minutes.
That is fine for a button pressed weekly — but "retry where appropriate" reads free
and is not, and the design should say what the user sees while it happens and after N
failures.

**"Retrieve only the rules needed for the decisions being made"** (§3, §5) is the
riskiest line in the note. Which progression rules apply is not knowable until the
decisions are known, and the decisions are what the model is making. Worse, the two
rules above are **cross-cutting** — they apply to every movement, every week. Retrieve
rules selectively and the failure mode becomes *"the rule that would have caught this
was not in the prompt"*: non-deterministic, unreproducible, and invisible in a passing
validator run.

Proposed principle: **retrieve data, send rules whole.** The rules are the one block
that should not be retrieved, and separately they are the block we already agreed not
to trim, on the grounds that the justification prose may be load-bearing for a small
model at ~30% unmeasured confidence.

---

## 6. Smaller notes

- **§7's product argument is weaker than its coherence argument.** Day-by-day
  generation need not break the frontend contract — the API can assemble six calls
  into one week and the app never sees the seams. The real objection is week-level
  coherence (two exposures per muscle, heavy/light pull days, rotation across days),
  which the note also makes and which is sufficient on its own.
- **§10 understates the gap.** It is not 146 tokens. Every number in both documents is
  bytes/4, which runs *optimistic* on dense JSON, and two of the six blocks are JSON.
  The true overage is unknown and probably larger.
- **Unverified:** whether gpt-oss-120b on Groq supports strict JSON-schema structured
  output. §9.5 assumes it.
- **Worth stating:** local inference is not an alternative here. A 120B model does not
  run on the hardware available, so hosted free-tier is the correct call, not a
  compromise.

---

## 7. Questions back

1. **What does Postgres buy the model hop that a context builder over the existing
   structs does not?** If the answer is "nothing, it is for durability", then we agree
   and it is a step-4 concern rather than a step-2 one.
2. **How does putting the movement library in Postgres square with Route A, which
   bundles it into the app and build-gates it?** Two authoritative copies is the drift
   we already have a script to prevent. Amend the ruling, or keep the library out of
   the DB?
3. **Which rules specifically would be retrieved selectively?** Naming them is the
   test. If the list includes anything cross-cutting, the approach needs a different
   shape.
4. **How does the validator enforce the two-exposure gate and the pain override?** If
   the answer is "pain state is resolved at ingest and stored", say so explicitly —
   that is a load-bearing design decision and it belongs in the doc, not implied.
5. **What happens after N failed validations?** Paste-import is the agreed fallback;
   is it still, and does the user see the failure or a silent retry?
6. **Is the constraint $0 forever, or $0 until milestone 1 answers?** Those imply
   different architectures. A one-off spend of a few dollars to get a definitive
   quality answer, then a decision, is a different project from a permanently free one.
7. **What is the real token count?** Nobody knows. Everything above rests on bytes/4.

---

## 8. Proposed running order

Keeps the note's step 1, inserts the thing it skips, defers the infrastructure.

1. **Build the validator.** Structural invariants first, since they are unambiguous.
   Calibrate against the real week 4 (which is known-good — if it fails a rule, the
   rule is wrong) and the 08-11 candidate. Decide separately how pain and two-exposure
   gating are represented.
2. **Make one real API call with the request that exists today.** This is the cheapest
   information in the entire project. If it succeeds, there is a candidate week to run
   through the validator built in step 1. **If it fails on rate limit, the error still
   settles the token count** — which retires every bytes/4 estimate in both documents.
   No database, no context builder, no schema. One call.
3. **Build the context builder against the existing structs.** Day-relevant movements,
   ladders for implements in play, history for those movements. Measure again. This is
   where the token work actually happens, and it needs no storage layer.
4. **Then Postgres**, when the reason is durability and resolved pain state — the
   reasons that are real — rather than prompt size. Absorb the lineage map and the
   `gym-profile` movements-map merge at migration time, not after.
5. **Keep week-at-once.** Agreed with the note, on the coherence argument. Day-by-day
   stays an escape hatch.

The difference between this and §9 is one call and about two weeks of infrastructure.
Step 2 either answers milestone 1 or tells us the real number. Both outcomes change
what gets built next; neither requires anything to be built first.
