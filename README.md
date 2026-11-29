# workouter-api

A Go backend in which an **LLM agent plans a person's gym training, one day at a time**, from
the history in a Postgres store. The model (`openai/gpt-oss-120b` on Groq) gets the day's facts,
can fetch more history through a tool, and submits a day. **A validator is the gate on that
submit:** a day that breaks a rule is refused with findings that say what would pass, and the
model tries again. Code supplies the facts, the tools, the loop and the guardrails. The model
makes the training calls.

It runs for one person, every training day. Its phone app is
[workouter](https://github.com/DinoWithCurls/workouter), which shows the plan and records the
log and decides nothing.

```mermaid
sequenceDiagram
  participant App as workouter (phone)
  participant API as API (Go)
  participant DB as Postgres
  participant LLM as gpt-oss-120b (Groq)
  App->>API: POST /v1/jobs (plan week 10, day 2)
  API->>DB: read the week: rules, person, library, history, decided days
  API->>LLM: system: rules + week context · user: the day's facts
  LLM-->>API: tool call get_history(movement) (only if needed)
  API-->>LLM: older sessions for that movement
  LLM-->>API: tool call submit_day(day)
  API->>API: validate against the rules and the days already decided
  alt refused
    API-->>LLM: findings: what failed, what would pass
    LLM-->>API: submit_day(fixed day)
  end
  API->>DB: store the accepted day
  App->>API: GET /v1/jobs/{id}, then the week
```

## Results so far

The question the project set itself: **does an agent constrained to this schema plan a week as
good as one the person actually trained?**

- **Week 9 was planned by the agent and picked in a blind A/B** against the same week planned by
  a Claude skill that had planned the earlier weeks. One weight was changed. It's one week, so it's
  a first yes, not a verdict.
- **Cost:** a day's first request is counted exactly before it is sent, and must fit Groq's
  free-tier gate (8,000 tokens per minute, prompt plus reply room). The first agent spent 13.6k
  tokens a day and hit its cap on day 5. Stating the limits as lines in the context instead of
  leaving the model to derive them took it to **5.3k a day, every day accepted on the first try**
  (week 5). The rules have grown since: week 9 cost **8.6k a day**, with four of six days needing
  one repair turn. That's the current cost to win back.
- **Quality against the real log:** on week 5, the agent's loads moved the way the person's
  actually did 60% of the time, against 34% for "repeat last week" (one sample).

`cmd/eval` produces these numbers, and `cmd/budget` the token table.

## Engineering choices

| choice | why |
|---|---|
| **The model plans; code never does** | A one-shot prompt without tools was tried first (24-36k tokens a week, clean in 2 of 6 runs, 42% of tokens spent on repairs). The agent with tools and a gate replaced it. Code works out facts and legal loads, and the model makes the calls. |
| **Validation as the submit gate** | `internal/validate` runs on every `submit_day`. Errors refuse the day and come back as findings that name what would pass. Warnings come back once, and the model may keep the day. A day that breaks a rule never reaches the store. |
| **Tokens are the budget, not latency** | Every turn re-sends the conversation, so the first message carries everything a day needs, tool results stay small, and state lives on the server. Counts are exact (`internal/tokens`, o200k_base). Groq's count differs by a measured constant (`tokens.AdmissionOverhead`). |
| **Rules sent whole, data by tool** | `RULES.md` is the head of the system prompt on every request, because a rule the model didn't think to fetch fails silently. History is a tool, because a fetch that fails, fails loudly. |
| **A derived table for history** | `ingest` distils every logged week into `week_digests`, one row per movement per week (carried load, reps, drops, pain flags), so the agent reads a summary, not raw logs. |
| **Golden-set regression on real data** | `cmd/validate -all -pins <file>` runs the checks over every stored week and compares the result with a reviewed list of expected findings. A new finding means a check got stricter, and a missing one means it got looser. |
| **Scenario tests for the hard cases** | `internal/eval/scenario` holds 40 synthetic situations (a hold in a sick week, three weeks away, a note that tries to instruct the model), each with a right day and one or two wrong ones. With a scripted model, CI proves the right day passes the gate and the grader, and that each wrong day is stopped. With the real model, the same run says whether it makes the call. |
| **Fakes at the model boundary** | The agent loop is tested against a scripted model (`Completer`). The store and API tests each get their own throwaway Postgres database. |

## Package map

| path | what it is |
|---|---|
| `cmd/server`, `internal/api` | HTTP API: library, weeks, day plans and logs, profile, asynchronous planning jobs ([docs/api.md](docs/api.md)) |
| `internal/agent`, `cmd/agent` | the agent loop, its tools (`get_history`, `submit_day`) and guards; the command plans days from the shell |
| `internal/daycontext` | context assembly: reads the store for a target week and renders the week context and each day's facts |
| `internal/validate`, `cmd/validate` | the checks a day must pass (real rungs, step size, injury constraints, first loads, shape) and the warnings. No database, no I/O |
| `internal/eval`, `cmd/eval` | scores generated weeks against the real week, a repeat-last-week baseline and a rules-only baseline; the scenario suite |
| `internal/store`, `migrations/` | Postgres reads and writes; the schema, numbered, checksummed and embedded in the binary |
| `internal/ingest`, `internal/digest`, `internal/classify` | rebuild `week_digests` from the stored weeks |
| `internal/seed`, `cmd/dbseed`, `cmd/dbmigrate`, `cmd/dbingest` | load the reference data and stored weeks, apply the schema, derive the history |
| `internal/tokens`, `internal/budget`, `cmd/budget` | exact token counts and the per-day budget check against the gate |
| `internal/groq` | Groq client: tool calls, retries on 429, 5xx and dropped connections, the real limit numbers kept from error bodies |
| `internal/workout` | the shared shapes: plan, log, library, implement ladders |
| `internal/note`, `internal/config`, `internal/testdb`, `cmd/token` | free-text sanitising before the model sees it; environment; per-test databases; minting device tokens |
| `deploy/` | one VM under systemd, shipped by CI over Tailscale on every merge to `main` ([deploy/README.md](deploy/README.md)) |

## Run it

Prerequisites: Go 1.27+, Docker.

```sh
cp .env.example .env            # fill in GROQ_API_KEY; the Postgres defaults work as they are
docker compose up -d            # Postgres on 127.0.0.1:5433
go run ./cmd/dbmigrate          # apply migrations/*.sql
go run ./cmd/dbseed             # load the JSON inputs (below)
go run ./cmd/dbingest           # derive week_digests, the history the agent reads
go run ./cmd/server             # the API on 127.0.0.1:8080
```

Before the first commit, `brew install pre-commit && pre-commit install`. The hook runs gitleaks
on what is staged, and CI's `secrets` job scans the whole history.

**Seed inputs** are data, not part of the repo. `dbseed` reads them from `-root` (default `..`):
`skill-v2/references/{movement-library,gym-profile,user-profile}.json` and
`plans and logs/week-N-plan.json` / `workout-log-week-N.json`. `implements` and a movement's id,
muscle and implements are append-only (a trigger refuses UPDATE and DELETE), so a stale app build
can never disagree with the server about what a movement is.

To start over: `docker compose down -v && docker compose up -d`, then the three `db` commands again.
`dbmigrate` refuses an applied migration that has since been edited (it compares checksums), and
`-status` lists applied and pending files.

A live device token (`go run ./cmd/token -new <name>`) is required for the server to listen beyond
loopback. On loopback `/v1` is open until the first token is minted.

### Commands that spend nothing

```sh
go test ./...                                             # DB tests need TEST_DATABASE_URL, or they skip
go run ./cmd/budget                                       # every day's first request, checked against the gate
go run ./cmd/agent -week 7 -days 1 -dry                   # a day's first message with token counts; no Groq call
go run ./cmd/agent -week 7 -days 1,2,3 -dry -check        # check each day's message drops nothing the store holds
go run ./cmd/validate -all -pins path/to/calibration.txt  # stored weeks against reviewed findings
go run ./cmd/eval -week 7 runs/*-agent-*.json             # score runs already on disk
```

### Commands that spend Groq tokens

```sh
go run ./cmd/agent -week 7 -days 1,4        # plan days 1 and 4; day 4 sees day 1 once accepted
go run ./cmd/eval -week 5 -n 1              # plan week 5 and score it against the stored week 5
```

Runs are written to `runs/` (gitignored).

## CI and deploy

Every PR runs `check` (gofmt, vet, staticcheck, govulncheck), `test` (race detector, a real
Postgres), `deploy` (the deploy kit on a fresh Ubuntu VM: install, enrol, refuse a second device,
roll back) and `secrets` (gitleaks over all history). A merge to `main` runs `ship`: it builds the
release and sends it to the VM over Tailscale SSH with a short-lived identity, as an account that
can only install a release.
