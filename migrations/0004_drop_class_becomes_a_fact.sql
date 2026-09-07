-- 0004_drop_class_becomes_a_fact.sql
--
-- Third and last change to how this table describes a load coming down.
--
-- `drop_class` tried to store WHY: none / consolidate_explicit /
-- consolidate_inferred, decided at ingest by matching words in a note. Across
-- weeks 1-5 the explicit branch fired ZERO times while the history contains at
-- least two unmistakable holds -- "We should keep the weights the same next
-- week" and "Don't up it for some times" -- neither of which the word list
-- matched. Widening the list was tried on 2026-09-07 and reverted the same
-- hour: it was overfitting to two sentences, and the next two would have been
-- phrased differently.
--
-- This is the same failure that broke the pain classification earlier the same
-- day, and it has the same fix. The reason a load moved lives in a sentence.
-- Substring matching cannot read a sentence. A model can, and a model is
-- reading this context at Phase 5 anyway -- so the store keeps the FACT and
-- keeps the NOTE beside it, and the reading happens where reading is possible.
--
-- What is lost: nothing that was ever right. `consolidate_explicit` never once
-- held a true value.
-- What is kept: `dropped`, which is arithmetic; `note`, which is his words;
-- `rep_slope`, which is measurement.
--
-- The rows are deleted and rebuilt rather than converted, for the same reason
-- as 0003: week_digests is derived in full from `weeks`, so a change here
-- costs `go run ./cmd/dbingest` and nothing else. That property is the reason
-- this table was allowed to exist at all, and it is why three schema changes
-- in one day cost three commands instead of three backfills.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests DROP CONSTRAINT week_digests_drop_class_known;
ALTER TABLE week_digests DROP COLUMN drop_class;
ALTER TABLE week_digests ADD COLUMN dropped boolean NOT NULL DEFAULT false;

COMMIT;
