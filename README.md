# workouter-api

The data layer for the workout system. The app is the view layer: it shows a
Plan and records a Log. This decides what the Plan should be.

Nothing here is a server yet. Milestone 1 is a question, not a product:

> Does a non-Claude model, constrained to the schema, produce something as good
> as the week you actually trained?

Everything else — routes, a DB keyed on device ID, EC2, Caddy — is plumbing that
is worthless if the answer is no.

## Where the data lives

Outside this repo, in the workout folder above it:

| Input | Path |
|---|---|
| Rules | `../skill-v2/SKILL.md` |
| The person | `../skill-v2/references/user-profile.json` |
| Movement library | `../skill-v2/references/movement-library.json` |
| Loading ladders | `../skill-v2/references/gym-profile.json` |
| Plans and logs | `../plans and logs/` |

Read, never copied. A duplicate inside this repo is drift waiting to happen —
the app has a `sync-skill-data` script that exists because that already happened
once.

## the database

Postgres is authoritative as of 2026-09-01. `SETUP.md` is the four commands;
this is what the pieces are.

| thing | what it is |
|---|---|
| `docker-compose.yml` | Postgres 17 on **:5433**, one service. `down -v` throws the data away in three seconds, which is what makes rewriting a migration cheap |
| `migrations/*.sql` | the schema, numbered, embedded in the binary |
| `cmd/dbmigrate` | applies them in order, exactly once each, one transaction per file |
| `cmd/dbseed` | loads `skill-v2/references/*.json` and `plans and logs/` |

`DATABASE_URL` is the only configuration. There is no "am I local" branch
anywhere in this code: the difference between this machine and a server is the
value of that one variable, which is what makes deploying a configuration
change rather than a rewrite.

Two rules the schema enforces rather than documents:

- **`movements`, `implements` and their join are append-only.** A trigger
  raises on UPDATE and DELETE. The app bundles a copy of these tables, and
  additive-only is the whole reason a stale bundle is harmless. Refining a
  ladder means INSERTing a rung between two existing ones.
- **An applied migration cannot be edited.** `dbmigrate` compares checksums and
  refuses, naming both. Write a new file, or throw the database away.

`issues` is deliberately not in the schema. It is deferred (design §9) until
week 6 is trained; nothing above assumes pain state exists, so it arrives later
as a new migration rather than a rewrite.

## probe0 — the three Phase 0 measurements

`go run ./cmd/probe0`. Reasoning cost at each effort level, whether
`cached_tokens` is ever reported, and whether strict `json_schema` holds. All
three gate the design and none of them need the database. See `SETUP.md`.

## measure

```sh
go run ./cmd/measure            # what the next week's request would cost
go run ./cmd/measure -raw       # the same request without the library projection
go run ./cmd/measure -week 4 -out /tmp/week4.txt
```

Sends nothing, needs no key. It answers the blocking question: the free tier is
per-request-fatal above 8k tokens, and a naive request is ~22.5k.

`~tokens` is a bytes/4 heuristic. It ranks the blocks and catches an
order-of-magnitude mistake; it is not a tokenizer. The real number arrives as
`usage.prompt_tokens` on the first call that is ever made.

## server

`measure` answers the offline half. This sends the request.

```sh
cp .env.example .env        # then paste the key in; .env is gitignored
go run ./cmd/server         # :8080, data root ..
go run ./cmd/server -addr :9090 -root /path/to/workout
```

The key is read from the environment first and from `.env` second, so an
exported value wins without editing the file. It is never a flag: flags land in
shell history and in `ps`.

| route | key needed | what it does |
|---|---|---|
| `GET /healthz` | no | what loaded, how many weeks, whether a key was found |
| `GET /v1/prompt` | no | `measure` over HTTP: blocks, bytes, est. tokens. Sends nothing |
| `POST /v1/generate` | yes | assembles and sends; returns the week, the usage, the rate limits |

`docs/workouter-api.postman_collection.json` imports into Postman with all six
requests set up. Run `healthz` first — `plansOnDisk: 0` means `-root` is wrong.

### POST /v1/generate

An empty body is valid and generates the next week with defaults.

```json
{
  "week": 7,
  "raw": false,
  "split": false,
  "model": "openai/gpt-oss-120b",
  "temperature": 0.3,
  "maxTokens": 0,
  "reasoningEffort": "low",
  "format": "",
  "dryRun": false,
  "includeReasoning": false
}
```

- **`week`** — 0 or absent means one past the last plan on disk.
- **`raw`** — full movement library instead of the projection. Roughly doubles
  the request; here to reproduce the comparison, not to be used.
- **`split`** — rules and person as a system message. Changes the artefact being
  measured, so the default is one user message containing exactly what `measure`
  prints, and `usage.prompt_tokens` stays comparable to the estimate.
- **`reasoningEffort`** — `low` | `medium` | `high` on gpt-oss. Reasoning tokens
  bill as completion tokens, so this is a rate-limit lever as well as a quality
  one.
- **`format`** — `json_object` constrains the reply to valid JSON. Schema-strict
  output is unverified on this model and deliberately not wired up.
- **`dryRun`** — assemble and report without sending.

### What the reply is for

The response carries `estTokens` (bytes/4) beside `usage.promptTokens` (real)
and their `estimateRatio`. That ratio is the answer to open question 7 in the
architecture review, and every number in both design docs moves with it.

Errors are not flattened. A non-2xx from Groq is returned with the upstream
status passed through and `upstreamBody` verbatim, plus `rateLimits` from the
`x-ratelimit-*` headers. **A 413 or a 429 is a successful experiment** — it
states the ceiling and the size of the request that hit it.

`planParsed` reports whether the reply contained a JSON object, and `plan` is it.
Nothing is validated and nothing is written to disk: the validator is milestone
1 step 1 and this is step 2.

Run against a stub to exercise the error paths without spending a call:

```sh
go run ./cmd/server -base-url http://127.0.0.1:8098
```

## scripts/run.py

Postman is fine for one call and bad for a sweep. Every run is kept under
`runs/` with a timestamp, because "what did this cost before we projected the
person" has to stay answerable next week.

```sh
./scripts/run.py all --label baseline     # health, prompt, probe -- all free
./scripts/run.py probe                    # the real prompt size, via rejections
./scripts/run.py generate --week 7 --reasoning low --label baseline
```

Standard library only. `--label` is appended to the filename; use it to say
what changed, or the measurement is an anecdote. `runs/index.log` is one line
per run.

## probe

`POST /v1/probe` measures the prompt without a request that fits.

The free tier rejects a full week before running it, so `usage.prompt_tokens`
is unreachable by the obvious route. The rejection carries a number instead:
`Limit 8000, Requested 9592`. Whether that counts the prompt alone or reserves
the completion decides what the number means, and the answer is two rejections
apart -- if it moves with `max_completion_tokens`, it reserves. Rejections are
free: a 413 leaves `x-ratelimit-remaining-tokens` untouched.

The reply states the finding in words, the prompt size it implies, and
`completionHeadroom` -- what is left of the per-minute budget for the reply.
**TPM counts prompt and completion together**, so headroom is the real
constraint. A prompt that fits under 8,000 with a 3,000-token week to write
still does not fit.
