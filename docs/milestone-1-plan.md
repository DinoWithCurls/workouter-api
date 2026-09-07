# Milestone 1 — the plan


> **SUPERSEDED 2026-09-02 by `generation-design.md`.** Its running order and its
> block-size table are replaced by measured figures — the day-scoped estimate below
> (~4,700) measures at **6,080** and does not clear the gate once anything is reserved
> for reasoning tokens. Kept as the record of how the day-scoping argument was reached.
> Do not plan from it.
> 
> **Amended 2026-09-07:** every token figure in this file is `bytes/4` or
> `bytes/4 × 1.177`, and **both are retired.** `internal/tokens` counts o200k_base
> exactly (local and Groq differ by a constant 71). Read this file for *why*,
> never for a number.

*Written 2026-09-01, at the end of a design session. Everything here is decided
unless marked **OPEN**. The rulings live in `../../workouter/docs/decisions.md`;
this document is the running order, and it stops existing once it is done.*

## The one sentence

**The model has never written a week.** Every task below exists to get one out of it.

## Why it hasn't

The gate is `prompt + max_completion_tokens ≤ 8000`, checked before the model runs.
Week 7's request measured **9,591 prompt tokens** on its own, and a week of JSON needs
roughly 2,500 to write — about 12,100 against 8,000. Closing that on a
week-at-once request means cutting a third *including the completion*, and the only
blocks big enough are `rules` and `person`, both load-bearing.

**There is no version of week-at-once that fits the free tier.** So the unit of
generation becomes a day. Week-at-once is still the destination — it wins on
coherence — but a day is the cheapest route to the verdict.

Measured block sizes (2026-08-31, real, ×1.177 over bytes/4):

| block | now | day-scoped | how |
|---|---|---|---|
| rules | 2,892 | ~2,300 | render `RULES_OF_CREATION.md` — rules whole, file-access scaffolding gone |
| person | 2,411 | ~1,200 | drop `retiredIssues` prose and notes addressed to a human reader |
| history | 2,510 | ~500 | cap at 3 exposures/movement, then scope to the day's ~12 of 46 |
| library | 1,204 | ~350 | day-relevant movements only |
| ladders | 481 | ~200 | implements actually in play |
| task + counters | 28 | ~150 | week-state handed over as facts |
| **total** | **9,591** | **~4,700** | + 2,500 reserved = ~7,200, clears 8,000 |

## The three layers

**Tier 0 — stable prefix, always sent, cached.** Rendered rules and the person's
durable facts, ~3,000 tokens, byte-identical across every call in a run. Groq does
automatic prefix caching on this model: 2h TTL, 50% discount, and **cached tokens do
not count towards rate limits**. So block order is load-bearing — most-stable first,
most-volatile last, and nothing dated or week-numbered early. The current order
(rules, person, library, ladders, history, task) is already right and must stay that
way deliberately.

**Tier 1 — computed per call, deterministic.** The day's candidate movements, ladders
for implements in play, digested history for those movements, and **week-state**.
Week-state is the trick that makes day-by-day safe: every week-level rule — rotation,
the 2-3 new movement cap, two exposures per muscle, heavy/light pairing — is a
**counter**, not a judgment. Counters computed by code and handed over as facts are
not rules the model has to remember to apply.

**Tier 2 — tools, for what code cannot predict.** `movement_history(patternId, n)`,
`ladder(implement)`, `movement_detail(id)`. Narrow, exact-lookup. A small escape hatch
on a mostly pre-planned request, not a ReAct loop. **Tools are for data. Rules are
assembled, never fetched** — rules 3 and 4 are cross-cutting, and a rule the model
did not think to fetch fails silently and unreproducibly.

## The generation shape — plan, then execute, per day

1. **Skeleton.** Rules + person + movement index + week-state. The model picks which
   movements, in which order, for this day. Small in, small out.
2. **Loading.** Code fetches history and ladders for exactly those movements — a
   `WHERE` clause, not a judgment — and the model assigns loads, reps, notes.
3. Repeat per day, carrying week-state forward. A final short call, or the server,
   composes `coachNotes`.

Each call clears the gate. Turn 2 onward is largely cached.

## The tables

The DB is **authoritative** as of 2026-09-01 — the app's bundled copy is downstream,
not a peer. Safe because changes to `movements`/`implements` are **additive only**:
a stale bundle can only be *missing* something new, never *wrong* about something old.
Enforce it — no `UPDATE` on those two tables, only `INSERT`. Refining a ladder means
*inserting* a rung between two existing ones.

| table | notes |
|---|---|
| `movements` | seeded, append-only. Absorb `gym-profile.movements` here at migration — one file modelled as two is a known defect |
| `implements` | ladders, basis, beyond-step. Append-only |
| `person` | body, goals, split, budgets, exclusions |
| `issues` | **resolved pain state.** The one table that cannot be derived: `clearsWhen` is a predicate over the log sitting in a JSON file as English prose. Resolve once at ingest, store with its clearing condition |
| `plans` / `logs` | written by the app, no AI involved |
| `week_digests` | versioned weekly summaries, computed once when a log lands. Caps history growth at source |
| `rules` | rule rows, versioned. **Assembled server-side, never fetched by the model** |

`movement_lineage` is a migration decision, not a table: all six orphaned `patternId`s
(`chest_press_machine`, `leg_curl`, `hip_adductor_abductor`) appear only in weeks 1-2,
library ↔ gym-profile are now aligned, and a 3-week history cap drops them anyway. Map
or drop them at migration.

**No `stations`.** Ruled 2026-09-01: the end goal is the plates. If 30kg on one machine
is heavier than 30kg on another he does less that day, and that is correct, not a
measurement error. Loads key on the movement.

## Load-drop handling — the ingest classifier

Ruled 2026-09-01. A load that comes down is read three ways and **what separates them
is the note, not the number**:

- **a body part named** → pain override (rule 4). Scoped to the *body part*, so it
  crosses movements. Lands in `issues`.
- **"hold"** → consolidate at this rung. Explicit.
- **nothing said** → consolidate. Inferred, and this is the default. Silence is legal
  input; the design does not get to demand a reason.

Consolidation exits through rule 3 — logged at that load, reps in range, not rated
hard, twice → advance. No parked loads.

**A drop is not the only shape.** What matters is prescribed vs actual across the sets
and the *slope*: 15/12/10 is ordinary fatigue, 15/8/5 is a collapse.

## Running order

1. **`git init` this repo.** It has never been under version control.
2. **`RULES_OF_CREATION.md`** — rules whole, scaffolding gone, plus the tool contract.
   Must fix the rep-target bug (below). `SKILL.md` is not to be edited.
3. **Schema + migration** from `skill-v2/references/*.json` and `plans and logs/`.
   Absorb the `gym-profile.movements` merge and the lineage map *at migration*.
4. **Issue resolution at ingest** — turn the prose `clearsWhen` into a stored predicate.
5. **Context builder** — tier 1 against the new store. Week-state counters first; they
   are what make a day safe.
6. **`POST /v1/generate-day`**, `maxTokens` set explicitly to a measured value.
7. **Probe it free** (`/v1/prompt`, `/v1/probe`) and confirm ~4,700 before spending a
   call. Do not trust bytes/4 — it runs 18% optimistic, ratio 1.177.
8. **Generate a day. Then a week.** This is the milestone.
9. **Validator**, as queries over the store rather than heuristics over a plan.

Steps 1-8 before 9 deliberately: the validator's weakest assumptions are all
assumptions about state only the DB holds, and a green validator answers "legal",
not "as good as the week he trained".

## OPEN — owed before the schema is frozen

- **The rep-target bug.** Week 5 day 3 prescribed `12-15` on a `leg_press` loaded to be
  heavy; the working range for that load is nearer `8-10`. He stayed inside the
  prescribed range and his legs hurt afterwards — so nothing in the log reads as a
  failure. `RULES_OF_CREATION` must pair the rep target with the load's intent, or the
  plan can be wrong while every number looks right. **This is the highest-value open
  item.**
- **`clearsWhen` still requires the load to return at the same or higher weight.**
  Under the load-drop taxonomy that can never fire after a consolidation, which parks
  the load — the exact ratchet `openIssuesNote` exists to prevent. Change to
  *pain-free at reps-in-range, or his say-so*. Requires editing his profile: **ask first**.
- **Does the app ever write `completed: false`?** The log schema carries the field;
  unverified whether any UI path sets it. "Could not complete" is the missing input
  that makes silent drops legible. UI gap or display gap — check before designing.
- **Silent-drop evidence per implement — deliberately not built.** Repeated unexplained
  drops on one implement would be the only signal its rung spacing is too wide, but n
  is far too small at seven weeks. Record events, act on nothing.
- **Reducing what the app bundles.** Opened by the DB-authoritative ruling, deferred
  until the DB is real.
- **Unverified assumptions:** whether `gpt-oss-120b` on Groq supports strict
  `json_schema` (fallback: `format: json_object` + the validator); whether it supports
  tool calling at all; whether the admission check counts cached or full tokens;
  `usage.cached_tokens` on the second call of a run.

*What would change all of this:* a paid tier removes the 8,000 gate and makes most of
it moot. The free path with no hindrances is a stated goal, so the gate stands.
