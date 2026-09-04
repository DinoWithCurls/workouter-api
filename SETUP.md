# Setting the database up

Four commands, once. Everything after this is `docker compose up -d`.

```sh
cd workouter-api

go mod tidy                     # writes go.sum; the first dependency this module has
cp .env.example .env            # then paste the Groq key in
docker compose up -d            # Postgres on :5433
go run ./cmd/dbmigrate          # apply migrations/*.sql
go run ./cmd/dbseed             # load the JSON files
```

`dbseed` prints what it wrote and — more importantly — what it dropped. Read
that block. It is the only place the six retired patternIds are ever mentioned
by name, and if a count there is not what you expect, the migration has a bug
rather than a policy.

## Checking it

```sh
go run ./cmd/dbmigrate -status
psql "$DATABASE_URL" -c "select count(*) from movements"        # 72
psql "$DATABASE_URL" -c "select count(*) from plan_slots"       # weeks 1-6, orphans dropped
psql "$DATABASE_URL" -c "select week, count(*) from log_exercises group by week order by week"
```

No psql on the machine? `docker compose exec db psql -U workouter workouter`.

## Starting over

The schema will be wrong before it is right. That is what this is for:

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed
```

Editing a migration that has already been applied is refused, on purpose —
`dbmigrate` compares checksums and says so. An applied migration is history.
Either write a new numbered file, or throw the database away with the line
above. While the schema is still being argued with, the second one is almost
always right.

## Phase 0 — the three measurements

These spend real Groq calls and must run where `api.groq.com` is reachable,
which is this Mac and not the cloud container.

```sh
go run ./cmd/probe0 -dry-run      # see what it would send, free
go run ./cmd/probe0               # all three, ~4 minutes
go run ./cmd/probe0 -only schema  # just one
```

It sleeps 65 seconds between calls because TPM is 8,000 per minute and
admission counts `prompt + max_completion_tokens` before the model runs. Two
3,000-token reservations inside one minute is a 429 that measures the rate
limiter instead of the model.

Results land in `runs/`, timestamped. The findings block at the end is written
in the vocabulary of `docs/generation-design.md` §5 and §15, so it says which
part of the design each number confirms or breaks.

**Probe 1 is the one that matters.** It sets the reserve, and the reserve sets
every budget in §5. If reasoning at low effort costs more than 2,000 completion
tokens, §15's first failure mode has fired and week-at-once is in question
again.
