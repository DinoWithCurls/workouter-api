-- 0016_digest_later.sql
--
-- later: the exposure whose load the row carries was done later in its session
-- than the exposure before it. A set that comes late in a session is done on
-- tired legs; the agent sees it marked, so one collapse in reps that follows a
-- later slot is not read as a bad session.
--
-- Rows are rebuilt rather than backfilled, as in 0003-0010 and 0014:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN later boolean NOT NULL DEFAULT false;

COMMIT;
