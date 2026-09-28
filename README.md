# workouter-api

The backend for a gym-training app. An **agent** (a language model with tools over this
service's Postgres store) plans the lifter's next week; this service holds the data, gives the
agent its tools, checks every plan before it is accepted, and measures the result.

The app (`../workouter`, React Native) shows a plan and records what was lifted. It decides
nothing.

**Where it stands (2026-09-28):** the store, ingest, validator, token accounting and evaluation
harness are built and tested. The agent's tool loop is designed (`docs/agent-design.md`) and not
yet built; the current generator is the one-shot prompt it replaces. There is no HTTP endpoint
yet. `STATE.md` says what is true today and what to run first.

## Layout

| path | what it is |
|---|---|
| `migrations/` | the schema, numbered, checksummed, embedded in the binary |
| `cmd/dbmigrate`, `cmd/dbseed`, `cmd/dbingest` | apply the schema, load the reference data and his weeks, derive the per-movement history |
| `internal/store` | Postgres reads and writes |
| `internal/validate` | the checks a plan must pass: real rungs, one step at most, injury limits, excluded movements, shape |
| `internal/tokens` | exact token counts (o200k_base), matched to Groq's |
| `internal/groq` | the Groq client, with retries for 429, 5xx and dropped connections |
| `internal/eval`, `cmd/eval` | repeatability across runs, and backtests against his real weeks beside a repeat-last-week baseline |
| `cmd/validate` | runs the checks over his six real weeks against 31 reviewed expected findings |
| `cmd/budget` | prints and asserts the size of every request |
| `RULES_OF_CREATION.md` | the training rules the model is given |

## Running it

`SETUP.md` has the database. Then:

```sh
go test ./...
go run ./cmd/validate -all      # the checks against his real weeks
go run ./cmd/budget             # request sizes, asserted
go run ./cmd/eval -week 5 -n 3  # spends Groq tokens: generate, then score against real week 5
```

`DATABASE_URL` and `GROQ_API_KEY` come from the environment or `.env`. Groq's free tier allows
8,000 tokens a minute and 200,000 a day, and every token counts: caching gives nothing on it.
