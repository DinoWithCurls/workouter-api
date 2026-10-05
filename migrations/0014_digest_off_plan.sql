-- 0014_digest_off_plan.sql
--
-- off_plan: the exposure whose load the row carries was work no plan asked for.
-- It is history like any other; the agent sees it marked, so it can tell a
-- choice made on the day from a prescription that was met or missed.
--
-- Rows are rebuilt rather than backfilled, as in 0003-0010:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN off_plan boolean NOT NULL DEFAULT false;

COMMIT;
