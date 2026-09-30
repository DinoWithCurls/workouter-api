-- 0010_digest_incomplete.sql
--
-- incomplete: the last exposure's log said "couldn't complete". That is an
-- outcome, not a difficulty, so the difficulty CHECK refuses it and ingest has
-- stored NULL since 0001. The consequence found on 2026-09-30: hammer_curl
-- failed at 7.5kg in weeks 5 and 6 (10/6, then 10/4), both rows read as "no
-- pain, not hard", and the validator refused a week 7 plan that took it down a
-- rung -- rule 4's two-exposure reduction, blocked by a lost field. Kept apart
-- from difficulty so both channels survive until the app sends one outcome.
--
-- Rows are rebuilt rather than backfilled, as in 0003-0007:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN incomplete boolean NOT NULL DEFAULT false;

COMMIT;
