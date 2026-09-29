# workouter-api

The backend for a gym-training app. An **agent** (a language model with tools over this
service's Postgres store) plans the lifter's training, one day at a time; this service holds
the data, gives the agent its tools, checks every day before it is accepted, serves the app,
and measures the result.

The app (`../workouter`, React Native) shows a plan and records what was lifted. It decides
nothing.

**Where it stands (2026-09-29):** the agent runs (one conversation per day, facts in the first
message, `get_history` and `submit_day` as tools, the validator as the gate on submit); the
HTTP API the app plugs into runs, locally and as a Docker image. `STATE.md` says what is true
today and what to run first; `docs/api.md` is the app's contract.

## Layout

| path | what it is |
|---|---|
| `cmd/server`, `internal/api` | the HTTP API: library, weeks, logs, profile, and asynchronous per-day generation (`docs/api.md`) |
| `internal/agent`, `cmd/agent` | the planning agent: the tool loop, its guards, and a command to run it on days of a week |
| `internal/prompt` | what the agent is told: the rules, and each day's facts read from the store |
| `internal/validate` | the checks a day must pass: real rungs, one step at most, injury limits, excluded movements, shape; and the warnings it hears once (anchor, variety, novelty) |
| `migrations/` | the schema, numbered, checksummed, embedded in the binary |
| `cmd/dbmigrate`, `cmd/dbseed`, `cmd/dbingest`, `internal/ingest` | apply the schema, load the reference data and his weeks, derive the per-movement history |
| `internal/store` | Postgres reads and writes |
| `internal/tokens` | exact token counts (o200k_base), matched to Groq's |
| `internal/groq` | the Groq client, with tool calls and retries for 429, 5xx and dropped connections |
| `internal/eval`, `cmd/eval` | the agent's weeks against his real ones, beside a repeat-last-week baseline |
| `cmd/validate` | the checks over his real weeks against 31 reviewed expected findings |
| `cmd/budget` | asserts every day's first request fits Groq's 8,000-token gate |
| `RULES_OF_CREATION.md` | the training rules, the agent's system prompt |
| `Dockerfile` | the server (and dbmigrate) as one 51 MB image |

## Running it

`SETUP.md` has the database. Then:

```sh
go test ./...
go run ./cmd/validate -all                 # the checks against his real weeks
go run ./cmd/budget                        # every day's request, asserted
go run ./cmd/agent -week 7 -days 1 -dry    # a day's first message and its tokens; spends nothing
go run ./cmd/server                        # the API on 127.0.0.1:8080
go run ./cmd/eval -week 5 -n 1             # spends Groq tokens: plan week 5, score it against the real one
```

`DATABASE_URL`, `GROQ_API_KEY` and (for the server off loopback) `API_TOKEN` come from the
environment or `.env`. Groq's free tier allows 8,000 tokens a minute and 200,000 a day, and
every token counts: caching gives nothing on it. A clean day costs ~5.5k.
