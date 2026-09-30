-- 0003_digest_pain_is_not_a_drop_class.sql
--
-- Pain is not a kind of load drop. `pain_override` was a value of `drop_class`,
-- which made pain a subcategory of "why did the load come down". But pain is
-- about the body and is reported whatever the load did, often on loads that
-- held or increased, so the question was never asked. Two orthogonal questions
-- were sharing one column and are separated here:
--
--   drop_class   what the LOAD did, and why. Mechanical.
--   pain_flag    whether the note reports something about the BODY. A flag for
--   pain_site    a human read, NOT a ruling.
--
-- The digest stops adjudicating pain: a note such as "started feeling some lock
-- in the shoulders instead of pain" cannot be resolved by a substring list. The
-- digest points at the note, and the ruling lives in the profile's openIssues.
--
-- Every row is deleted rather than migrated. week_digests is derived in full
-- from `weeks`, so a change here costs `go run ./cmd/dbingest`, not a backfill.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN pain_flag boolean NOT NULL DEFAULT false,
    ADD COLUMN pain_site text;

-- Three values now. `pain_override` is gone: it was a statement about the body
-- in a column about the load.
ALTER TABLE week_digests DROP CONSTRAINT week_digests_drop_class_known;
ALTER TABLE week_digests ADD CONSTRAINT week_digests_drop_class_known
    CHECK (drop_class IN ('none', 'consolidate_explicit', 'consolidate_inferred'));

-- A site without a flag is a bug in ingest, not a state the store should hold.
ALTER TABLE week_digests ADD CONSTRAINT week_digests_site_needs_flag
    CHECK (pain_site IS NULL OR pain_flag);

CREATE INDEX week_digests_pain_idx ON week_digests (week DESC) WHERE pain_flag;

COMMIT;
