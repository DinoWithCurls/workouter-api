-- 0004_drop_class_becomes_a_fact.sql
--
-- `drop_class` tried to store WHY a load came down (none / consolidate_explicit
-- / consolidate_inferred), decided at ingest by matching words in a note. The
-- reason lives in a sentence and substring matching cannot read one: explicit
-- holds such as "keep the weights the same next week" were never matched.
--
-- The store now keeps the FACT and the NOTE beside it, and the reading happens
-- where reading is possible, in the agent:
--
--   dropped    arithmetic: the load came down between exposures
--   note       the user's words
--   rep_slope  measurement
--
-- The rows are deleted and rebuilt rather than converted, as in 0003:
-- week_digests is derived in full from `weeks`, so `go run ./cmd/dbingest`
-- restores it.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests DROP CONSTRAINT week_digests_drop_class_known;
ALTER TABLE week_digests DROP COLUMN drop_class;
ALTER TABLE week_digests ADD COLUMN dropped boolean NOT NULL DEFAULT false;

COMMIT;
