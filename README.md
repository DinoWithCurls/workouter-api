# workouter-api

The backend for a gym-tracker app. A tool-using planning agent (Groq's
`openai/gpt-oss-120b`) plans each training day from a Postgres store: it fetches
the history it needs through tools, writes the day, and submits it. A validator
is the gate on submit, so a day that breaks a check is refused with findings that
name what would pass. The app shows the plan and records what was lifted; it
decides nothing.

Go 1.27, Postgres 17, no framework. The only external services are Groq and the
database.

## How the agent works

One conversation per training day.

1. `internal/daycontext` reads the store once for the target week and builds the
   day's facts: the day's movements and their implement ladders, recent history
   per movement, open issues and constraints already resolved to movements, the
   days of the week already decided, and the limits those days fix. The facts go
   in the first message, one line per movement. The system prompt is the rules
   (`RULES.md`, numbered rules sent whole) and a block that is the same for every
   day of the week: the person, what they asked, their open issues and the gym's
   ladders.
2. `internal/agent` offers two tools, `get_history` (a movement's older
   exposures) and `submit_day`. The model calls them one at a time.
3. `submit_day` is the gate. `internal/validate` judges the day beside the days
   already decided. Errors refuse it and the findings come back in the tool
   result; warnings (judgement calls such as a copied day) come back once and the
   model may keep the day as it is.
4. The conversation ends the moment a submit is accepted. The accepted day goes
   into the week's plan, and the next day starts a fresh conversation.

Tokens are the budget, not time. Every turn re-sends the whole conversation, so
the design keeps the first message complete, tool results small, and state on the
server rather than in the conversation. A clean day is one model turn of about
5.5k tokens.

## Package map

| path | what it is |
|---|---|
| `cmd/server`, `internal/api` | HTTP API: library, weeks, logs, profile, asynchronous per-day generation ([docs/api.md](docs/api.md)) |
| `cmd/agent`, `internal/agent` | the agent loop, its tools and guards; the command runs it on days of a week |
| `internal/daycontext` | the agent's context: reads the store for a target week, loads the rules, renders the day's facts |
| `internal/validate` | the checks a day must pass (real rungs, step size, injury constraints, first loads, shape) and the warnings (anchor, variety, novelty); no database, no I/O |
| `cmd/validate` | the checks over every stored week, compared with a reviewed file of expected errors |
| `internal/store` | Postgres reads and writes |
| `migrations/` | the schema, numbered, checksummed, embedded in the binary |
| `cmd/dbmigrate`, `cmd/dbseed`, `cmd/dbingest` | apply the schema, load the reference data and stored weeks, derive the per-movement history |
| `internal/seed` | what `dbseed` does: read the JSON inputs, insert them, report drift and orphans |
| `internal/ingest`, `internal/digest`, `internal/classify` | distil stored weeks into `week_digests`: carried load, reps, drops, pain flags |
| `internal/tokens`, `cmd/budget` | exact token counts (o200k_base) and the per-day budget assertion |
| `internal/groq` | Groq client with tool calls and retries (429, 5xx, dropped connections) |
| `internal/eval`, `cmd/eval` | scores generated weeks for repeatability and against a stored week, beside a repeat-last-week baseline and a rules baseline (last week with each allowed load taken literally) |
| `internal/workout`, `internal/config` | the shared training types (plan, log, library, gym); `.env` and environment handling |

## Running it

Prerequisites: Go, Docker.

```sh
cp .env.example .env            # fill in GROQ_API_KEY; the Postgres defaults work as they are
docker compose up -d            # Postgres on 127.0.0.1:5433
go run ./cmd/dbmigrate          # apply migrations/*.sql
go run ./cmd/dbseed             # load the JSON inputs (see below)
go run ./cmd/dbingest           # derive week_digests, the history the agent reads
go run ./cmd/server             # the API on 127.0.0.1:8080
```

`.env` carries both the container credentials (`POSTGRES_DB_NAME`,
`POSTGRES_DB_ADMIN`, `POSTGRES_DB_ADMIN_PASSWORD`, interpolated into
`docker-compose.yml`) and the client's view of them (`DATABASE_URL`). They are
the same account said twice and must agree. No trailing spaces: Compose keeps
them, and a role named `admin ` fails authentication like a wrong password.
Before the first commit, `brew install pre-commit && pre-commit install`: the hook runs
gitleaks on what is staged, and CI's `secrets` job scans the whole history.

A live API token (`go run ./cmd/token -new <name>`, one per device) is required for the
server to listen beyond loopback; on loopback `/v1` is open until the first token is minted.

**Seed inputs.** `dbseed` reads them from `-root` (default `..`, the parent of
this repo); they are data, not part of the repo:

```
<root>/skill-v2/references/movement-library.json
<root>/skill-v2/references/gym-profile.json
<root>/skill-v2/references/user-profile.json
<root>/plans and logs/week-N-plan.json
<root>/plans and logs/workout-log-week-N.json
```

`dbseed` prints what it wrote and what it did not: movement ids that stored weeks
reference but the library lacks, and counts of logged rows missing information.
`implements` is append-only (a trigger refuses UPDATE and DELETE); so are a
movement's id, muscle and implements, and the row itself. A seed that disagrees
with the stored rows on any of those fails and names the fields. A movement's
display text (name, spot_it, youtube, cues) is updated from the file, one line
printed per movement. `-reset` deletes weeks and digests and reloads them; `-dry-run` reports
only. To start over completely:

```sh
docker compose down -v && docker compose up -d
go run ./cmd/dbmigrate && go run ./cmd/dbseed && go run ./cmd/dbingest
```

An applied migration that has since been edited is refused (`dbmigrate` compares
checksums). `go run ./cmd/dbmigrate -status` lists applied and pending files.

### Commands that spend nothing

```sh
go test ./...
go run ./cmd/budget                                       # every day's first request, asserted against the gate
go run ./cmd/agent -week 7 -days 1 -dry                   # a day's first message with token counts; no Groq call
go run ./cmd/agent -week 7 -days 1,2,3 -dry -check        # assert each day's message drops nothing the store holds
go run ./cmd/validate -all -pins path/to/calibration.txt  # stored weeks against reviewed errors
go run ./cmd/validate -week 4                             # one stored week
```

`cmd/agent` and `cmd/server` read `GROQ_API_KEY` from the environment or `.env`;
`-dry` makes no request.

### Commands that spend Groq tokens

```sh
go run ./cmd/agent -week 7 -days 1,4        # plan days 1 and 4; day 4 sees day 1 once accepted
go run ./cmd/eval -week 5 -n 1              # plan week 5 and score it against the stored week 5
go run ./cmd/eval -week 7 -n 3 -dry         # what an eval would cost; spends nothing
go run ./cmd/eval -week 7 runs/*-agent-*.json   # score runs already on disk; spends nothing
```

Runs are written to `runs/` (gitignored).

### Calibration pins

`validate -all` does not ask for zero errors, because stored weeks that were
really trained are not always clean. It asks for exactly the errors listed in a
pins file, each one reviewed: a new error means a check got stricter or broke, a
missing one means a check got looser. The file is tab-separated,
`week<TAB>check<TAB>where<TAB>why`, with `#` comments. The pins describe the
stored data, so they live outside the repo and are passed with `-pins <file>`;
`-all` without `-pins` is an error. `go run ./cmd/validate -all -pins f.txt -pin`
rewrites the file from what the run finds now (existing comments and reasons are
kept; new lines arrive without a reason, add one).

## How token cost is measured

Groq admits a request on prompt plus `max_completion_tokens` against the
tier's per-minute limit (8,000 TPM on the free tier for this model) before the
model runs. `internal/tokens` counts exactly under o200k_base. Against Groq's
reported `prompt_tokens` the difference is a constant 71 tokens of chat template
per request, and the admission gate counts three more; `tokens.AdmissionOverhead`
is that 74. `cmd/budget` prints, for every day of a week, the tokens of the first
request and what it leaves of the gate for the reply, and exits non-zero if any
day leaves less than `-reserve` or the rules exceed their ceiling. `cmd/eval`
reports tokens per generated week.

## Layout notes

- `RULES.md` is the training rules, at the head of the agent's system prompt.
- The API contract is in [docs/api.md](docs/api.md).
- Deploying is [deploy/README.md](deploy/README.md): one VM, the binaries under systemd.
  CI installs the same kit on a fresh Ubuntu VM on every PR.
