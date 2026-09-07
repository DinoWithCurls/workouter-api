# Setting the database up

Five commands, once. Everything after this is `docker compose up -d`.

```sh
cd workouter-api

go mod tidy                     # writes go.sum; the first dependency this module has
cp .env.example .env            # then fill in the Groq key and the Postgres credentials
docker compose up -d            # Postgres on :5433
go run ./cmd/dbmigrate          # apply migrations/*.sql
go run ./cmd/dbseed             # load the JSON files
```

`.env` carries **both** the container credentials and the client's view of them:
`POSTGRES_DB_NAME`, `POSTGRES_DB_ADMIN` and `POSTGRES_DB_ADMIN_PASSWORD` are
interpolated into `docker-compose.yml`, and `DATABASE_URL` is what the Go code
reads. They are the same account said twice and they must agree. Two things that
look like a wrong password and are not:

- **A trailing space.** Compose keeps it. `POSTGRES_DB_ADMIN=admin ` creates a
  role literally named `admin `, and every connection then fails authentication.
- **A `$` in the password.** Fine in the file, fine in the URL if percent-encoded
  as `%24`, and silently eaten if you ever `export DATABASE_URL="...$3124..."`
  in a double-quoted shell.

`dbseed` prints what it wrote and — more importantly — what it did not. Read that
block. It is the only place the six retired patternIds are ever named, and the
only place the §12 counts are measured. If a count is not what you expect, that
is a bug rather than a policy.

## What is in there

Six tables (cut from seventeen on 2026-09-07; see
`../workouter/docs/decisions.md`). Two are seeded once and never written again,
one holds the person, one holds every week as the document it already is, one
holds the digests, one holds the rules.

```sh
go run ./cmd/dbmigrate -status
psql "$DATABASE_URL" -c "select count(*) from movements"    # 72
psql "$DATABASE_URL" -c "select count(*) from implements"   # 9
psql "$DATABASE_URL" -c "select week, kind, source from weeks order by week, kind"
```

That last one should show plans for weeks 1-6 and logs for weeks 1-5, all
`migrated`. A row marked `generated` is something this system wrote, and telling
the two apart is the whole of milestone 1.

No psql on the machine? `docker compose exec db psql -U "$POSTGRES_DB_ADMIN" "$POSTGRES_DB_NAME"`.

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

`go run ./cmd/dbseed -reset` is the smaller hammer: it deletes the weeks and the
digests and reloads them, leaving `movements` and `implements` alone. Those two
are append-only at the database level, so a re-seed of them is `DO NOTHING` and
a changed movement name is a new row's problem, not an `UPDATE`.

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

**Ran 2026-09-06** — `runs/20260906-184100-probe0-phase0.json`. Reasoning is
cheap, caching is unobservable, strict `json_schema` holds. The reserve is
over-provisioned and is to be re-measured at agent 1's real prompt size.
