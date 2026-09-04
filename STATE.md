# Where this is, as of 2026-09-04

*Rewrite this file at the end of every session. It is the thing a new session
reads to find out what is true right now, and a stale one is worse than none.*

## In one line

The store is **written but never run**. Nothing here has been compiled, no
database has ever existed, and no Groq call has been made from it. Docker is
not installed on the Mac; that is the one thing standing between this file and
a real answer.

## The state of each phase

| phase | what it is | state |
|---|---|---|
| 0 | three measurements — reasoning cost, cached tokens, strict json_schema | **written, never run.** `cmd/probe0`. Needs only the Groq key |
| 1 | git init, schema, migration | **written, never run.** Needs Docker |
| 2 | ingest — digests, load-drop classifier, ladder state | not started |
| 3 | context builder with the §5 budget asserted per block | not started |
| 4 | `RULES_OF_CREATION.md` | not started, and deliberately last |
| 5 | generate a day, then a week — **the milestone** | not started |
| 6 | validator as queries over the store | not started |

**The model has still never written a week.** Nothing below changes that, and
nothing counts until it does.

## What to do first, in order

Phase 0 does not need Docker. Do it while Docker installs.

```sh
cd workouter-api

# 1. Phase 0 — needs only the Groq key. ~4 minutes.
go run ./cmd/probe0 -dry-run     # free, shows what it would send
go run ./cmd/probe0

# 2. Then, once Docker Desktop is installed AND RUNNING:
go mod tidy                      # writes go.sum; pgx is the first dependency
docker compose up -d
go run ./cmd/dbmigrate
go run ./cmd/dbseed
```

`SETUP.md` has the detail and the start-over recipe.

**Probe 1 is the one that matters.** It measures what reasoning costs, which
sets the reserve, which sets every budget in `docs/generation-design.md` §5. If
low effort costs more than ~2,000 completion tokens, §15's first failure mode
has fired: agent 1 goes back to day-scoped and week-at-once dies again. Read
the findings block `probe0` prints; it is written in §5 and §15's vocabulary.

## What is not yet true

- **Nothing has been compiled.** The Go was written in a session with no Go
  toolchain. Argument counts were checked against placeholders by hand and the
  SQL's assumptions were checked against the real JSON, but `go build` is still
  the first real test. Expect a type error or two on the first run.
- **Docker is not installed** (confirmed with him, 2026-09-04). Postgres does
  not need installing separately — the compose file brings its own. `psql` is
  optional; `docker compose exec db psql -U workouter workouter` covers it.
- **`go.sum` does not exist.** `go mod tidy` writes it and needs the network.
- The container is on **:5433**, not 5432, so an existing local Postgres cannot
  collide. `lsof -i :5433` should be silent before the first `up`.

## What the last session decided

Full entries in `../workouter/docs/decisions.md` (2026-09-04). In brief:

- **Build locally first; deployment is not on the critical path.** The milestone
  is a question and no server answers it. The whole deployment cost was paid up
  front instead: `DATABASE_URL` is the only configuration and there is no "am I
  local" branch anywhere, so deploying later is a config change. Host still
  open; managed Postgres beside the binary beats one EC2 box, because owning
  backups of the only copy of the training history is a real cost.
- **The six orphaned patternIds are dropped, not mapped.** No lineage table.
  `dbseed` prints every dropped row by patternId with counts.
- **`completed: false` is answered, and the answer is not the expected one.**
  It IS written (7 rows). But `difficulty: "couldn't complete"` also exists
  (6 rows), and two of those also say `completed: true`. Two channels for one
  fact, disagreeing. Stored as found, not reconciled.

## What is owed, and by whom

In `../workouter/review_doc.md` under *Open 2026-09-04*:

1. **The app owes one outcome channel.** `completed:false` or
   `difficulty:"couldn't complete"` — pick one, or state which wins.
2. **The app owes the effective implement on export.** 62 of 74 logged rows do
   not say what their number means, and `ladder_state` is keyed on
   movement × implement × rung, so those rows cannot enter it at all. This is
   now blocking, not cosmetic.
3. **The app owes day-level `notes`.** The load-drop classifier keys on the
   note; weeks 1-6 have none, so every migrated drop classifies as
   "nothing said".

Still parked, unchanged: `issues` and everything in `generation-design.md` §9,
until week 6 is trained.
