# workouter-api

A Go backend in which a language model (`openai/gpt-oss-120b`, on Groq's free tier) plans gym training one
day at a time from the training log in Postgres, and code checks every day it proposes before storing it. I
built it to plan my own training from what I actually lifted. The phone app is
[workouter](https://github.com/DinoWithCurls/workouter).

It has planned the training since week 9. For that week the agent and a hand-run Claude prompt both planned
the same days, the two plans were compared without knowing which was which, and the agent's was the one
trained.

In the app, from first-time setup to a planned Day 1 (the model took 2 seconds here):

https://github.com/user-attachments/assets/c9c5c74b-3db3-4172-9b73-a26dec31b121

## How a day gets planned

```mermaid
sequenceDiagram
  participant App as Phone app
  participant API as API
  participant DB as Postgres
  participant LLM as gpt-oss-120b on Groq
  App->>API: plan day 2 of week 10
  API->>DB: read the week, the history, the days already planned
  API->>LLM: rules + the week + the day's exercises
  LLM->>API: get_history(exercise), only if needed
  API->>LLM: older sessions of that exercise
  LLM->>API: submit_day(day)
  API->>API: check it against the rules and the week
  alt refused
    API->>LLM: what failed and what would pass
    LLM->>API: submit_day(changed day)
  end
  API->>DB: store the accepted day
  App->>API: fetch the planned day
```

1. The app asks for a day (`POST /v1/jobs`). The server answers at once and plans in the background.
2. `internal/daycontext` reads the week from the database and writes the model's first message: each exercise
   in the day, its last three sessions, the loads it may use, and any injury notes that apply. The system
   message is [`RULES.md`](RULES.md) followed by what stays the same all week: the person, what they asked
   for, and the gym's equipment.
3. The model has two tools. `get_history` returns older sessions of one exercise. `submit_day` proposes the day.
4. `internal/validate` checks a proposed day against the rules and the days already planned that week. A load
   that isn't a real step on that machine, a jump of two steps at once, or an exercise an injury rules out gets
   the day refused, and the reply tells the model what would pass. Some things are warnings instead, such as a
   day that copies the one before it. The model sees those once and can keep the day anyway.
5. The first accepted day is stored, and the next day starts a new conversation.

Each request is counted before it's sent (`internal/tokens`, the o200k_base encoding), because Groq's free tier
rejects any request whose prompt plus reply room is over 8,000 tokens. The first message carries everything a
day usually needs, and tool replies are kept short.

## Cost and evaluation

| | tokens per day | days accepted on the first try |
|---|---|---|
| first version, week 5 (Sept) | 13.6k | 4 of 6, then it hit its cap |
| limits written out for the model, week 5 (Oct) | 5.3k | 6 of 6 |
| current prompt, week 9 (Nov) | 8.6k | 2 of 6 |

The rules file is 1,062 tokens, down from 1,840 in the first version, and a day's first request is 4.1k to 4.6k
(`go run ./cmd/budget`). Week 9 cost more because four of its six days were refused once and needed a second
turn, and each turn re-sends the whole conversation.

`cmd/eval` plans a past week again and compares it with what was actually lifted. On week 5 the agent's loads
moved the same way as the real ones for 9 of 15 exercises; repeating the previous week unchanged gets 34%. That
is one week of data.

`cmd/validate -all` runs the checks over every logged week and compares the findings with a reviewed list, so a
check that gets stricter or looser shows up as a diff. `internal/eval/scenario` has 40 made-up situations, such
as a sick week, three weeks away, or a note that tries to instruct the model. Each has a right day and a wrong
one, and CI checks that the right one passes and the wrong one doesn't.

## Running it locally

Requires Go 1.27 and Docker.

```sh
cp .env.example .env            # add GROQ_API_KEY; the database defaults work as they are
docker compose up -d            # Postgres on 127.0.0.1:5433
go run ./cmd/dbmigrate
go run ./cmd/dbseed             # exercise library, gym, profile and logged weeks
go run ./cmd/dbingest           # the per-exercise history the model reads
go run ./cmd/server             # http://127.0.0.1:8080
```

`dbseed` reads JSON from the folder above this repo (`-root`), since the training data isn't part of the code:
`skill-v2/references/` for the library, gym and profile, and `plans and logs/` for past weeks.

No Groq calls:

```sh
go test ./...                                   # DB tests skip unless TEST_DATABASE_URL is set
go run ./cmd/budget                             # first-request size of every day, against the 8,000 limit
go run ./cmd/agent -week 7 -days 1 -dry         # print a day's first message and its token count
go run ./cmd/validate -all -pins <file>         # the checks over every logged week
```

Groq calls:

```sh
go run ./cmd/agent -week 7 -days 1,4            # plan days 1 and 4 of week 7
go run ./cmd/eval -week 5 -n 1                  # plan week 5 again and score it
```

`brew install pre-commit && pre-commit install` adds a gitleaks hook before commits.

## Where things are

| path | |
|---|---|
| `cmd/server`, `internal/api` | the HTTP API ([docs/api.md](docs/api.md)) |
| `internal/agent`, `cmd/agent` | the model loop and its two tools |
| `internal/daycontext` | what the model is told about a day |
| `internal/validate`, `cmd/validate` | the checks on a proposed day |
| `internal/eval`, `cmd/eval` | scoring planned weeks against logged ones; the 40 scenarios |
| `internal/store`, `migrations/` | Postgres |
| `internal/ingest`, `internal/digest` | per-exercise, per-week history built from the logs |
| `internal/seed`, `cmd/db*` | loading data, applying the schema |
| `internal/tokens`, `internal/budget` | token counting and the per-day size check |
| `internal/groq` | the Groq client, with retries |
| `deploy/` | one small VM, updated by CI on every merge to `main` ([deploy/README.md](deploy/README.md)) |

## Limitations

There is one user. A phone signs in with a key built into the app plus its Android ID, so anyone with the APK
could enroll if no phone were already enrolled; real accounts come before a second user. Most of the token cost
is retries after a refused first try, which is the next thing to reduce.
