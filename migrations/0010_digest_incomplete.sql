-- 0010_digest_incomplete.sql
--
-- incomplete: the last exposure's log said "couldn't complete". That is an
-- outcome, not a difficulty, so the difficulty CHECK refuses it and ingest
-- stored NULL, losing the field: two failed exposures in a row read as "no
-- pain, not hard", which blocked a legitimate reduction under rule 4's
-- two-exposure test. It is kept apart from difficulty so both channels survive.
--
-- Rows are rebuilt rather than backfilled, as in 0003-0007:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN incomplete boolean NOT NULL DEFAULT false;

COMMIT;
