-- 0015_jobs_idempotency_reasons.sql
--
-- kind: what a job does. Only "plan" exists; the column is where another kind
-- goes without a new resource.
--
-- idempotency_key, request_hash: the app sends a key with each request to
-- start a job, so a retry after a dropped connection gets the job it already
-- started instead of starting (and paying for) a second one. The hash is of
-- the request, so a key reused for a different request is refused rather than
-- answered with the wrong job.
--
-- reason: why a job or a day failed, for the app: {"code", "text", "retryAt"}.
-- `error` stays as the technical record.

BEGIN;

ALTER TABLE jobs
    ADD COLUMN kind text NOT NULL DEFAULT 'plan' CHECK (kind IN ('plan')),
    ADD COLUMN idempotency_key text,
    ADD COLUMN request_hash text,
    ADD COLUMN reason jsonb;

CREATE UNIQUE INDEX jobs_idempotency ON jobs (person_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

ALTER TABLE generated_days
    ADD COLUMN reason jsonb;

COMMIT;
