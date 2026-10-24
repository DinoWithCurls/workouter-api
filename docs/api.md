# The API the app talks to

`cmd/server`, code in `internal/api`. Everything is JSON. The app shows a Plan and
records a Log; the agent decides.

## Auth

Every `/v1` route needs `Authorization: Bearer <token>`. `/healthz` does not.
There is one token per device, minted with `go run ./cmd/token -new <name>` (shown once;
only its SHA-256 is stored), listed with `-list`, and revoked with `-revoke <name>`: the
next request with it is a 401. Until the first token is ever minted, `/v1` is open and the
server only listens on loopback (a laptop); from then on every request needs a live token,
even if all are later revoked, and the server refuses a public address with none live.

**Whose data** comes from the token, never from the URL. Today every token is the one
person (`default`); a token row carries a `person_id`, so a second user would be a second
token for another person, and no route changes.

**Limits.** Per token: 5 requests a second (burst 20) on all of `/v1`, and `POST /v1/jobs`
6 an hour (burst 3). Per client address: 10 requests a minute (burst 10) that fail auth,
after which the address gets 429 before its token is even looked up. A refusal is
`429` with `Retry-After` in seconds and `{"error": "...", "code": "rate_limited"}`.
The address is the connection's; with `-trust-forwarded` it is the last hop of
`X-Forwarded-For`, for a proxy on the same machine.

Errors are always `{"error": "<what went wrong, in words>"}` with a 4xx or 5xx. The per-day
routes and the jobs add a stable `"code"` the app can branch on; the rest gain one as they
move to the per-day contract.
A 500 never carries internals; the server log has them.

## Routes

**`docs/examples/` holds one example of each response** (and `day-log.json` is also a valid
PUT body). They are the contract with the app: `internal/api/examples_test.go` serves every
response and fails when its keys or JSON types depart from the example, and the app's
schemas parse the same files. Change an example and the code together.

| method | path | does |
|---|---|---|
| GET | `/healthz` | `{"ok":true}`, or 503 `{"error":"unavailable"}` when Postgres is not answering (the cause is logged, not sent) |
| GET | `/v1/library` | `{"movements":[{id, muscle, name, implements, spotIt, youtube, cues, romVariants?, defaultRomVariant?}], "implements":{id: {label, basis, rungs, beyondStep, inverted}}}`. The library the app fetches and keeps. `romVariants` (`{variantId: {label, cues}}`) and `defaultRomVariant` are present only on a movement that has them (a dip, upright or leaning). A movement's id, muscle and implements never change; its text may |
| GET | `/v1/weeks` | `{"weeks":[{week, plan, log, planDays, phase, trainedDays, sets}]}`; `plan`/`log` is the source (`migrated`, `generated`, `app`, `pasted`) or absent. `phase` is the week's, or the latest earlier week's (`build` before any). `trainedDays` counts logged days with sets, or a cardio block done without sets (the days never planned again); `sets` is every logged set, off-plan included. A plan week is not a calendar week: one can take two or three to train |
| GET | `/v1/weeks/{w}` | the week as the app renders it: `{week, phase, days:[{day, type, label, plan, log, offPlanAllowed}]}`. The days come from the profile's split, so a week with no plan yet still has all its days. `plan`: `none`, `planning` (a job is on it), `ready`, `failed` (the latest attempt was refused). `log`: `none`, `partial`, `done` (every planned exercise has something logged). Any week from 1 is a 200 |
| PUT | `/v1/weeks/{w}/plan` | stores a plan the person pasted as the week's plan, over whatever is there (the old one is kept in `week_history`); its source is `pasted`, the coach never plans or replans it, and slot ids in it are dropped and assigned fresh, so a day log written against the old plan no longer matches. The body is the plan as the app imports it: `{week, days:[{dayNumber, label, exercises:[...]}]}`; fields the server does not know are kept. 400 when it is not JSON or not a plan, `week` is not the URL's, it has no days, or the days are not numbered 1 to N each once; 413 over 128 KB. Everything else is a finding: **200 `{stored, findings:[{severity, check, where, message}]}`**, `severity` `error` or `warn`, `[]` when clean. `?dryRun=true` stores nothing and answers `{findings}`. 409 `planning` while a job is open; 409 `no_profile` with no profile to check against |
| GET | `/v1/weeks/{w}/days/{d}/plan` | one day: `{day, label, generatedAt, source, exercises}`, each exercise with its `slotId`. 404 when the day has no plan |
| GET | `/v1/weeks/{w}/days/{d}/log` | one day's log: `{day, loggedAt, bodyweightKg, notes, entries:[{slotId, insteadOf, patternId, implement, sets:[{weightKg, reps}], outcome, difficulty, notes, performedOrder}]}`, with an `ETag` header. `slotId` null is off-plan; `insteadOf`, on an off-plan entry only, is the slot it replaced (a machine was busy), which the history then counts as swapped rather than skipped; `outcome` is `completed`, `incomplete` or `skipped`. A day logged before slots is read in this shape too (entries matched to slots by movement, the outcome read from the old fields). 404 when the day has no log |
| PUT | `/v1/weeks/{w}/days/{d}/log` | the day, whole; the week's other days are left as they are. **Replacing a stored day needs its `ETag` in `If-Match`**: 428 `if_match_required` without it, 412 `stale` when it no longer matches (read the day again and merge). Sending the day exactly as stored is a retry: 200 with `"changed": false`, no `If-Match` needed. 400 `invalid` names the field: `day` must match the path, a `slotId` must be a slot of that day's plan and carry that slot's movement (a different movement is an off-plan entry), `insteadOf` must be a slot of that day's plan, only on an off-plan entry, and not a slot logged with sets, a movement must be in the library, `skipped` has no sets, `difficulty` is easy/moderate/hard. Unknown fields are refused, not dropped. 413 over 64 KB, 20 entries or 10 sets. Each replaced day is kept (`day_log_history`). Notes are stored as sent; the history keeps 500 characters of each, cleaned of control characters and chat-format markers, and shows the model 200 in quotes. Rebuilds the history and returns `{stored, week, day, changed, digests, painNotes}` (this day's notes that mention the body) and the new `ETag` |
| GET | `/v1/weeks/{w}/days/{d}/movements` | what the day offers for off-plan work: `{day, type, movements:[{patternId, implements, last:{weightKg, implement, week}, limitedBy:[{id, level}]}], leftOut:[{patternId, excluded, blockedBy:[id]}]}`. The day type's movements plus cardio (a rest day, or a day past the split: cardio only), less excluded movements and any an open issue or hold blocks, the same as the agent's candidates. `last` is the latest logged load, this week included, to pre-fill; absent when never logged or when it is 0 (cardio, bodyweight). `limitedBy` names the issues and holds that limit the movement without removing it, so the app can say why a load is held. `leftOut` is the day type's movements that are not offered and why: `excluded` (never planned) or `blockedBy` (the open issues and holds that block it), so the app can say what is missing |
| POST | `/v1/jobs` | body `{"kind":"plan","week":8,"days":[1]}`; `days` omitted is every training day with neither a plan nor logged sets (a backtest: every training day). Send an `Idempotency-Key` header (printable ASCII, up to 200 characters): the same key again returns the job it started (200), whatever became of it; the same key with a different body is 422 `idempotency_mismatch`. **202** with the job and `Location: /v1/jobs/{id}`. 400 `invalid` for a day that is not a training day of the schedule (a rest day) or is listed twice. 409 `day_has_logs` for a day with logged sets (never planned again; add off-plan instead), `real_week` for a week that was trained or pasted (plan it with `"backtest":true`, which never writes), `nothing_to_plan`, or `job_open`: **one open job per person**, and asking for days the open job already has returns it (200). **429** with `Retry-After` and `resetsAt`: `daily_budget` (60,000 tokens a UTC day) or `rate_limited` (a day planned 3 times today; backtests excepted). 503 `busy` when the queue is full |
| GET | `/v1/jobs/{id}` | `{"job":{id, kind, week, days, backtest, status, spent, error, reason}, "days":[{day, accepted, plan, tokens, error, reason}], "steps":[{day, n, at, text}]}`. `status`: `queued`, `running`, `done` (ran to the end; each day says whether it was accepted), `failed` (stopped early). `reason` is `{code, text, retryAt}`: `text` is the words to show, `retryAt` when trying again can work. Codes: `checks`, `token_cap`, `daily_budget`, `model_limit`, `model_error`, `no_movements`, `not_stored`, `day_has_logs` (sets were logged while the job waited), `stopped`, `busy`, `internal`. `error` is the technical record. `steps` is what the job did, a line at a time, in order by `day` then `n` and written as it happens (the days appear only when they end): `Planning Day 3 · Legs`, `Looked up 6 weeks of Leg Press`, `Checked the plan: ... Fixing it.`, `Day 3 accepted: 6 exercises`, `Stopped: ...`, `Skipped: Day 3 has logged sets`. `text` is made by the server and is plain words to show as is; `[]` before the first |
| GET | `/v1/profile` | the profile document. 404 `no_profile` on a first run, before any `PUT`; the weeks, a day's movements and `POST /v1/jobs` answer 409 `no_profile` then |
| PUT | `/v1/profile` | replaces the profile, or creates it on a first run. Refused (400) unless it reads the way the agent reads it; an unknown top-level key is refused, not dropped. 413 over 32 KB or with any text field over 2,000 characters; 422 if it would make a day's first request too big to send (the profile goes whole into every turn). **Every replaced version is kept** (`person_history`), and a re-seed from the profile file no longer overwrites it |
| GET | `/v1/profile/view` | the profile for display: `{profile, names}`. `profile` is the stored document with each movement id inside a text field replaced by the movement's name; a field that is exactly an id (`patternId`, `scope` entries) is left as it is, because the app keys on it, and object keys are never changed. An id counts only as a whole word (`leg_press` in `no leg_press today`, not in `xleg_press`). `names` maps every id that appears anywhere, in either kind of field, to its name; `{}` when none. With no profile stored it answers as `GET /v1/profile` does |

Every exercise in a stored plan has a `slotId`, assigned by the store when the
day is stored and never changed after. A day planned again gets new slots.

## Generation is per day

The agent plans **one day per conversation**. A job plans the
days it was given, in order, and **each accepted day is in the week's plan the
moment it is accepted**. The app's flow:

1. `POST /v1/jobs {"kind":"plan","week":8,"days":[1]}` with a fresh `Idempotency-Key`
   when the user asks for day 1 (omit `days` for the whole week). On a dropped
   connection, send the same request with the same key.
2. Poll `GET /v1/jobs/{id}` while it is `queued` or `running`: every 2 s for the
   first 20 s, then every 5 s. A clean day takes one model turn, ~20-40 s
   including Groq's rate limiting; a day with a repair, about twice that.
3. When the day shows `accepted: true`, `GET /v1/weeks/8/days/1/plan` has it.
   A day with `accepted: false` has a `reason` to show. A job that runs out of
   today's budget, or meets the model's own daily limit, stops there with a
   `reason` whose `retryAt` says when; a rate limit is waited out only up to a
   minute.
4. While it runs, `steps` says what it is doing; show the newest, or all of them.
   A step is never edited or removed, so the app can keep what it has shown and
   add the ones it has not (the key is `day` and `n`).

One worker runs jobs one at a time (the free tier is one conversation at a
time). Only one process calls the model per Groq key: the server holds a lock
in Postgres for its key, and `cmd/agent` or `cmd/eval` on the same key and
database refuses to start while it does (and the server's jobs wait while one
of them runs). A deployed server has a key of its own. A job survives a server restart and does not redo days it had finished.

A day with logged sets is never planned again, so its logged entries never lose
the slots they filled. If sets arrive while a job waits, the job leaves that day
alone (`day_has_logs`).

## What a client does with it

- **Per-day generation**: a "plan this day" action on a day with no plan, a
  pending state while the job runs, and the day appearing when it is accepted.
- **Log sync**: `PUT` each day's log as it goes, with the `ETag` from the last read or write in
  `If-Match`; on 412, read the day again and merge.
- **Library**: `GET /v1/library`, kept by the client; there is no bundled copy.
- **Profile**: `GET`/`PUT /v1/profile`; show open issues with their `clearsWhen`.
- The token belongs in the client's secure storage, not in the bundle.

## Running it

```sh
go run ./cmd/server                                   # 127.0.0.1:8080, open until a token is minted
go run ./cmd/server -addr :8080                        # reachable from the emulator; needs a live token
docker build -t workouter-api . && docker run -p 8080:8080 -e DATABASE_URL=... -e GROQ_API_KEY=... workouter-api
```

Flags: `-job-cap` (tokens one job may spend, default 60,000), `-max-out`,
`-effort`, `-rules`, `-trust-forwarded`. Logs are JSON lines on stdout: one per request
(method, matched route, status, ms, token name, client address; never a header or a
body), and one per agent turn with its tokens.
