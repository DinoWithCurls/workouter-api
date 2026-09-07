# Context management: what the field actually does, and what we should do


> **SUPERSEDED 2026-09-02 by `generation-design.md`, and §2 below is now known to be
> wrong.** Prefix caching does *not* lower the admission number: Groq subtracts cached
> tokens from the limit **after processing**, so the gate is charged in full every call.
> §2's correction to the earlier 3.5x claim therefore does not license multi-turn
> retrieval on token grounds, and tool-calling is ruled out of milestone 1 on different
> evidence — there is nothing large enough to be worth retrieving. The three-tier model
> in §3 survives and is carried forward. Kept as the record of the argument.
> 
> **Amended 2026-09-07:** every token figure in this file is `bytes/4` or
> `bytes/4 × 1.177`, and **both are retired.** `internal/tokens` counts o200k_base
> exactly (local and Groq differ by a constant 71). Read this file for *why*,
> never for a number.

**Status:** research note. Nothing built.
**Date:** 2026-08-31
**Supersedes:** the token arithmetic in my earlier argument against tool-based
retrieval, which was wrong. See §2.
**Corrected 2026-08-31:** the lineage entry in §4 overstated the urgency; the
six orphaned ids are confined to weeks 1-2. Measurement in the row itself.

---

## 0. Three findings that change the design

Everything below rests on these. Two are measured from Groq's own docs, one is
published research.

**1. Groq caches prompt prefixes automatically, and cached tokens do not count
against the rate limit.** Available on `gpt-oss-120b` today, no code change, 2
hour TTL, 50% cost discount, `usage.cached_tokens` reports the hit. This is the
finding that kills the objection to multi-turn retrieval: the resent
conversation, which is what makes tool-calling look expensive, is exactly the
stable prefix that caches.

**2. The daily budget is not the constraint.** Free tier on `gpt-oss-120b` is
30 RPM, 8,000 TPM, 1,000 RPD, **200,000 TPD**. A six-call generation costing
~33,000 tokens is 16% of one day. The only real gate is the per-request one:
prompt + `max_completion_tokens` must clear 8,000, checked before the model
runs.

**3. More context makes output worse, not just dearer.** Chroma's context-rot
study across 18 models found performance degrades with input length *on simple
tasks*, and that a single topically-related distractor measurably lowers
accuracy. Their LongMemEval comparison: focused ~300-token inputs near-perfect,
full ~113k inputs materially degraded, on current frontier models with full
reasoning.

That third one is the argument this project should have been making. Our 9,591
token request is, for any single decision inside it, mostly distractors: 46
movement histories when a push day touches maybe 12, `retiredIssues` prose,
design justifications addressed to a human reader. Cutting it is a **quality**
intervention that happens to also be a cost one.

---

## 1. What the field actually does

Anthropic's guidance names the tradeoff directly: the goal is "the smallest
possible set of high-signal tokens that maximize the likelihood of some desired
outcome", and the two strategies are

- **just-in-time** — the agent holds lightweight identifiers and loads content
  at runtime through tools; slower, but working memory stays focused; and
- **pre-loading** — retrieve up front; faster and more predictable; suits
  stable, less dynamic domains.

with most production agents landing on a **hybrid**: some context loaded up
front for speed, tools available for discovery. Alongside those, three
long-horizon techniques matter here: **compaction** (summarise history and
reinitialise), **structured note-taking** (persist state outside the window),
and **sub-agents** (isolated context, returning 1-2k token summaries).

On retrieval architecture specifically, the pattern taxonomy is routing,
ReAct, and plan-and-execute — and the reported result is that
**plan-and-execute achieves higher completion rates at lower cost** than ReAct
loops, because planning is separated from execution rather than interleaved.
The costs of the loop are real: roughly 3x a single-pass retrieval for
multi-hop, with failure modes that are ours to own — retry loops, tool
selection errors, run-to-run inconsistency.

**Where RAG fits.** Vector RAG is the wrong tool for this data and the
consensus is unambiguous about why: embeddings are for similarity search over
unstructured text at a scale you cannot enumerate. Our corpus is 72 movements,
9 implements, one person, and a few hundred logged sets — all structured, all
enumerable, all queried by exact predicates. "The last three exposures of
`smith_machine_bench_press`" is a `WHERE` clause and an `ORDER BY`. Retrieval
here is real and necessary; *vector* retrieval is not, and adding an embedding
store would be solving a problem we do not have.

The retrieval that pays off is **structured, and mostly deterministic**.

---

## 2. Correction: the 3.5x claim was wrong

I argued repeatedly that tool-calling costs ~3.5x under an 8,000 TPM cap,
because every turn resends the conversation. The mechanism is real. The
conclusion was not, for two reasons I had not checked:

- **prefix caching.** Turn N+1 shares its whole prefix with turn N and lands
  seconds later, well inside the 2 hour TTL. Cached tokens do not count against
  TPM. The resend is close to free.
- **the earlier decision to retire caching was about a different path.** The
  architecture review is right that a *weekly* workload has a cold cache every
  time. It is cold for the first call of a run and hot for every call after it.
  Multi-turn is precisely the case caching was built for, and the review
  flagged the retry path as worth one measurement for exactly this reason.

So the honest position: **multi-turn retrieval is affordable here**, and the
remaining costs are latency and the loop's failure modes, not tokens.

This needs one measurement to confirm — `usage.cached_tokens` on the second
call of a run. It is the first thing to check once anything is generating.

---

## 3. What to build

Three layers, and the discipline is about **who decides** what enters each.

### Tier 0 — stable prefix, always sent, cached

The rendered rules and the person's durable facts. ~3,000 tokens, byte-identical
across every call in a run and across weeks.

Two constraints follow from prefix caching, and they are the reason ordering is
not cosmetic:

- **most-stable content first, most-volatile last.** A cache hit is a prefix
  match, so a single changed byte early invalidates everything after it. Rules,
  then person, then per-day material, then the task. The current block order is
  already right; it just has to stay that way deliberately.
- **nothing volatile in tier 0.** No timestamps, no "generated at", no week
  number. Those belong in the task block at the end.

**Rules stay whole in tier 0.** Store them as rows — versioned, diffable,
inspectable, which is worth having — but assemble them server-side. The reason
is not size, it is failure shape: rules 3 and 4 (the two-exposure gate, the pain
override) apply to every movement in every week, and a rule the model did not
think to fetch fails silently and unreproducibly. A movement it failed to fetch
fails loudly. **Tools for data, assembly for rules.**

### Tier 1 — computed per call, deterministic

What the code knows is needed before the model speaks: the day's candidate
movements, the ladders for implements actually in play, the digested history for
those movements, and the week-state block — what has already been prescribed
this week, how many new movements are spent, which muscle groups have had their
second exposure.

That last one is the trick that makes day-by-day work. Every week-level rule —
rotation, the 2-3 new movement cap, two exposures per muscle, heavy/light
pairing — is a **counter**, not a judgment. Counters computed by code and handed
over as facts are not rules the model has to remember to apply.

### Tier 2 — tools, for what the code genuinely cannot predict

`movement_history(patternId, n)`, `ladder(implement)`, `movement_detail(id)`.
Narrow, exact-lookup, cheap to render. Used when the model wants a movement the
day's candidate set did not include, or wants to look further back than the
digest carries.

Not a ReAct loop over everything. A small escape hatch on a mostly
pre-planned request — which is the hybrid the field converged on, and the
plan-and-execute shape that reports better completion at lower cost.

### The generation shape

**Plan, then execute, per day.**

1. **Skeleton.** Rules + person + movement index + week-state. Model picks which
   movements, in which order, for this day. Small in, small out.
2. **Loading.** Code fetches history and ladders for exactly those movements —
   a `WHERE` clause, not a judgment — and the model assigns loads, reps, notes.
3. Repeat per day, carrying week-state forward. A final short call, or the
   server, composes `coachNotes` from the assembled week.

Each call clears the 8,000 gate comfortably. Turn 2 onward is largely cached.
The context each decision sees is small and almost entirely relevant, which is
the thing the context-rot research says will make the output better.

---

## 4. The tables

The four proposed are right. Three additions, each of which is painful to
retrofit and nearly free to include now.

| table | notes |
|---|---|
| `movements` | seeded, read-only. Absorb `gym-profile.movements` here — one file modelled as two is already a known defect |
| `implements` | ladders, basis, beyond-step |
| `person` | body, goals, split, budgets, exclusions |
| `issues` | **resolved pain state.** The one thing that genuinely requires a database: `"Ankle of one leg and the base of another hurting"` cannot be parsed by a validator, so it is resolved once at ingest and stored, with its clearing condition |
| `plans` / `logs` | written by the app, no AI involved |
| `week_digests` | **versioned weekly summaries.** Computed once after each log lands rather than recomputed per request. Caps history growth permanently and survives every later redesign |
| `rules` | rule rows, versioned. Assembled server-side, not fetched by the model |
| `movement_lineage` | **the alias map — insurance, not a rescue.** Six `patternId`s in the logs have no library entry (`leg_curl` → `seated_leg_curl`, `hip_adductor_abductor` split in two). Measured 2026-08-31: all six appear **only in weeks 1-2**, and library ↔ gym-profile are now perfectly aligned, so the forward cleanup did happen. With history capped to the last 3 weeks these drop out of the prompt on their own, and their progression value — a first fortnight back after a year off — is near zero. So: a migration decision (map or drop), not an emergency. The table earns its place against the *next* rename, which will land on a movement with live history |

`libraryVersion` stays the one guard between the app's bundled copy and the
server's.

---

## 5. Against the four goals

**Learn to build good agents.** The layered/hybrid design, plan-and-execute,
prefix-cache-aware prompt ordering, and deterministic-vs-agentic boundaries are
the transferable parts. A one-shot mega-prompt teaches nothing.

**Scalable.** Tier 1 is bounded by the size of a day, not the length of
training history. `week_digests` caps the growth term at source. Year three
costs what week seven costs.

**Compatible with the app.** Unchanged: the app renders cues, spotIt and
YouTube from its bundled copy; the API sends none of them. Paste-import stays
as the fallback, so nothing the person relies on breaks if generation fails.

**Free path, no hindrances.** 200k TPD against ~33k for a weekly run is 6× of
headroom. Per-call requests land near 4-5k against an 8,000 gate. Caching keeps
the multi-turn burn well under the per-minute cap. The free tier stops being a
wall and becomes a budget with room in it.

---

## 6. Where this sits in the project's own record

This note is research, not a ruling. The decisions and the measured facts live where
the project keeps them:

- `../../workouter/docs/decisions.md`, entry **2026-08-31 — The first real call, and
  the caching correction** — every measured number, and what it overturns.
- `../../workouter/review_doc.md` — open items, rulings owed, and the corrected status
  of step 2.
- `decisions.md`'s **2026-08-06 movement/station** entry is upstream of everything in
  §4 here: two chest presses and two lat pulldowns whose numbers are not comparable,
  and nothing in the log records which machine was used. A schema built before that is
  settled will encode the wrong thing.
- The **2026-08-09 config-layering ruling** conflicts with the `movements` and
  `implements` rows proposed in §4: the library and loading defaults are bundled and
  build-gated, and only the person travels over the wire. Either the server keeps a
  copy purely for prompt assembly with `libraryVersion` as the guard, or that ruling is
  amended on purpose. Not in a migration script by accident.

## 7. What to measure before believing any of this

1. **`usage.cached_tokens` on the second call of a run.** The whole §2
   correction rests on it. One measurement.
2. **Whether the admission check counts cached tokens.** Docs say cached tokens
   are subtracted *after* processing, which suggests admission uses the full
   count. If so, every individual call must still clear 8,000 nominally — which
   the layered design does anyway, but it decides whether tier 0 can grow.
3. **Whether `gpt-oss-120b` on Groq supports tool calling and strict
   `json_schema`.** Both are assumed and neither is verified.
4. **Whether a smaller focused prompt actually produces a better week.** The
   research says it should. This project has never once seen the model's
   output, and that remains the only question that can sink the design.

---

## Sources

- [Effective context engineering for AI agents — Anthropic](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [Prompt Caching — Groq](https://console.groq.com/docs/prompt-caching)
- [Rate Limits — Groq](https://console.groq.com/docs/rate-limits)
- [Context Rot: How Increasing Input Tokens Impacts LLM Performance — Chroma](https://www.trychroma.com/research/context-rot)
- [Agentic RAG: Architectures, Tradeoffs, and How to Build It — Mastra](https://mastra.ai/articles/agentic-rag)
- [Context engineering: memory, compaction, and tool clearing — Claude Cookbook](https://platform.claude.com/cookbook/tool-use-context-engineering-context-engineering-tools)
