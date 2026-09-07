-- 0003_digest_pain_is_not_a_drop_class.sql
--
-- Phase 2 ran on 2026-09-07 and got the pain classification wrong in both
-- directions. Five notes in six weeks report pain; the classifier caught none
-- of them and raised one false positive on `pec_deck_fly` week 3, whose note
-- reads "I feel it was the two chest press types" -- a machine, not a body
-- part, matched because a body-part word alone was allowed to mean pain.
--
-- The false negatives are the design error. `pain_override` was a value of
-- `drop_class`, which made pain a subcategory of "why did the load come down".
-- Rule 4 is an OVERRIDE: it is about the body and it fires whatever the load
-- did. Three of the five notes sit on loads that held or increased, so the
-- question was never asked. One of them -- week 5 `leg_press`, "Ankle of one
-- leg and the base of another hurting" -- is the evidence cited in the live
-- `openIssues` entry for the knee-and-achilles problem. Ingest discarded it.
--
-- Two orthogonal questions were sharing one column. They are separated here:
--
--   drop_class   what the LOAD did, and why. Mechanical.
--   pain_flag    whether the note reports something about the BODY. A flag for
--   pain_site    a human read, NOT a ruling.
--
-- The digest deliberately stops adjudicating pain. He already maintains
-- `openIssues` by hand -- dated, with a `clearsWhen` on every entry -- and it
-- is better than keyword matching will ever be: one of the five notes reads
-- "started feeling some lock in the shoulders instead of pain", which no
-- substring list is going to resolve. The digest points at the note. The
-- ruling stays with him, and later with `issues` (§9).
--
-- Every row is deleted rather than migrated. week_digests is derived in full
-- from `weeks`, which is the entire reason it is the only derived table in the
-- schema: a change here costs `go run ./cmd/dbingest`, not a backfill. That
-- property is worth more than the 87 rows being thrown away.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN pain_flag boolean NOT NULL DEFAULT false,
    ADD COLUMN pain_site text;

-- Three values now. `pain_override` is gone: it was never a way for a load to
-- move, it was a statement about his body wearing a load column's clothes.
ALTER TABLE week_digests DROP CONSTRAINT week_digests_drop_class_known;
ALTER TABLE week_digests ADD CONSTRAINT week_digests_drop_class_known
    CHECK (drop_class IN ('none', 'consolidate_explicit', 'consolidate_inferred'));

-- A site without a flag is a bug in ingest, not a state the store should hold.
ALTER TABLE week_digests ADD CONSTRAINT week_digests_site_needs_flag
    CHECK (pain_site IS NULL OR pain_flag);

CREATE INDEX week_digests_pain_idx ON week_digests (week DESC) WHERE pain_flag;

COMMIT;
