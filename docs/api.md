# The API the app talks to

`cmd/server`, code in `internal/api`. Everything is JSON. The app shows a Plan and
records a Log; the agent decides. Verified end to end on 2026-09-29 against a
scratch database, both run locally and from the Docker image.

## Auth

Every `/v1` route needs `Authorization: Bearer <API_TOKEN>`. `/healthz` does not.
Without `API_TOKEN` set, the server only listens on loopback (fine on a laptop,
refused on a public address).

**Whose data** comes from the token, never from the URL. Today there is one token and one
person (`default`). A second user is a second token mapped to a `user_id` on the
tables (B6); no route changes, so the app written against this contract keeps working.

Errors are always `{"error": "<what went wrong, in words>"}` with a 4xx or 5xx.
A 500 never carries internals; the server log has them.

## Routes

| method | path | does |
|---|---|---|
| GET | `/healthz` | `{"ok":true}`, or 503 when Postgres is not answering |
| GET | `/v1/library` | `{"movements":[{id, muscle, name, implements, spotIt, youtube, cues}], "implements":{id: {label, basis, rungs, beyondStep, inverted}}}`. The same data the app bundles; movements are only ever added, never changed |
| GET | `/v1/weeks` | `{"weeks":[{week, plan, log, planDays}]}`; `plan`/`log` is the source (`migrated`, `generated`, `app`) or absent |
| GET | `/v1/weeks/{w}/plan` | the plan, verbatim, in the app's Plan schema. Header `X-Source`. 404 when there is none |
| GET | `/v1/weeks/{w}/log` | the log, verbatim. 404 when there is none |
| PUT | `/v1/weeks/{w}/log` | the app's export of the week's log (the whole week, as the app exports it today). The `week` inside must match `{w}`. Replaces the stored log; **the one it replaces is kept** (`week_history`). Rebuilds the history the agent reads. Returns `{"stored":true, "digests":N, "painNotes":[...]}`: the notes from **this week** that mention the body, so the app can offer to turn one into an open issue |
| POST | `/v1/weeks/{w}/generate` | body `{"days":[1]}` (or `{}` for every training day the plan does not have yet). **202** with the job; `Location: /v1/jobs/{id}`. 409 if `{w}` is a week he trained from (his real plan is never overwritten; `"backtest":true` plans it without writing) |
| GET | `/v1/jobs/{id}` | `{"job":{id, week, days, status, spent, error}, "days":[{day, accepted, plan, tokens, error}]}`. `status`: `queued`, `running`, `done`, `failed` |
| GET | `/v1/profile` | the profile document |
| PUT | `/v1/profile` | replaces the profile. Refused (400) unless it reads the way the agent reads it; an unknown top-level key is refused, not dropped. **Every replaced version is kept** (`person_history`), and a re-seed from `user-profile.json` no longer overwrites it |

## Generation is per day

The agent plans **one day per conversation** (ruled 2026-09-29). A job plans the
days it was given, in order, and **each accepted day is in the week's plan the
moment it is accepted**. The app's flow:

1. `POST /v1/weeks/7/generate {"days":[1]}` when he opens day 1 (or `{}` for the
   whole week at once).
2. Poll `GET /v1/jobs/{id}` every few seconds. A clean day takes one model turn,
   ~20-40 s including Groq's rate limiting; a day with a repair, about twice that.
3. When the day shows `accepted: true`, `GET /v1/weeks/7/plan` has it.
   A day with `accepted: false` has an `error` that says why (a check it could
   not satisfy, or the token cap).

One worker runs jobs one at a time (the free tier is one conversation at a
time). A job survives a server restart and does not redo days it had finished.

Replacing a day that already has logged sets does not touch the log: logs and
plans are separate documents.

## What the app has to change (with the design update, A2)

- **Per-day generation**: a "plan this day" action on a day with no plan, a
  pending state while the job runs, and the day appearing when it is accepted.
  Today the app imports a whole week's JSON at once.
- **Log sync**: `PUT` the week's log after a session instead of exporting a file.
- **Library refresh**: `GET /v1/library` instead of (or on top of) the bundle.
  Every movement ID needs a diagram in `src/components/diagrams`; CI fails
  otherwise (it did on 2026-09-29).
- **Profile page (A3)**: `GET`/`PUT /v1/profile`; show open issues with their
  `clearsWhen`.
- The token goes in the app's secure storage, not in the bundle.

## Running it

```sh
go run ./cmd/server                                   # 127.0.0.1:8080, no token
API_TOKEN=... go run ./cmd/server -addr :8080          # reachable from the emulator
docker build -t workouter-api . && docker run -p 8080:8080 -e DATABASE_URL=... -e GROQ_API_KEY=... -e API_TOKEN=... workouter-api
```

Flags: `-job-cap` (tokens one job may spend, default 60,000), `-max-out`,
`-effort`, `-rules`. Logs are JSON lines on stdout: one per request, and one
per agent turn with its tokens.
