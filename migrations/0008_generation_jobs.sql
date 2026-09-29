-- 0008: the API generates days asynchronously, and a log can arrive from the
-- app more than once a week.
BEGIN;

-- A job is one request to plan some days of one week. One worker runs them in
-- order: the free tier's 8,000 tokens a minute is one conversation at a time.
CREATE TABLE jobs (
    id          text PRIMARY KEY,
    week        int  NOT NULL CHECK (week > 0),
    days        int[] NOT NULL,
    -- A backtest plans a week that already has his real plan, to measure the
    -- agent against it. It never writes to `weeks`.
    backtest    boolean NOT NULL DEFAULT false,
    status      text NOT NULL DEFAULT 'queued'
                CHECK (status IN ('queued', 'running', 'done', 'failed')),
    spent       int  NOT NULL DEFAULT 0,
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Every day a job planned, accepted or not, with every turn it took. This is
-- the record `cmd/eval` and the token ledger read; nothing here is ever
-- rewritten.
CREATE TABLE generated_days (
    job_id      text NOT NULL REFERENCES jobs (id),
    week        int  NOT NULL,
    day         int  NOT NULL,
    accepted    boolean NOT NULL,
    day_doc     jsonb,
    turns       jsonb NOT NULL DEFAULT '[]'::jsonb,
    tokens      int  NOT NULL DEFAULT 0,
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (job_id, day)
);

-- A week's log or generated plan can be replaced; the version it replaces is
-- kept here first. The app exports the whole week each time, so a later export
-- is normally a superset -- and "normally" is why the old one is kept.
CREATE TABLE week_history (
    week        int  NOT NULL,
    kind        text NOT NULL,
    source      text NOT NULL,
    doc         jsonb NOT NULL,
    replaced_at timestamptz NOT NULL DEFAULT now()
);

-- A log sent by the app is its own source: not migrated from the files, and
-- not generated.
ALTER TABLE weeks DROP CONSTRAINT weeks_source_known;
ALTER TABLE weeks ADD CONSTRAINT weeks_source_known
    CHECK (source IN ('migrated', 'generated', 'app'));

COMMIT;
