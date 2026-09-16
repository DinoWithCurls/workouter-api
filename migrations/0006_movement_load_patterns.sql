-- 0006_movement_load_patterns.sql -- what a movement asks of a joint.
--
-- The gap this closes, in one sentence: the knee-and-achilles issue's handling
-- names "deep loaded knee flexion", "open-chain knee extension" and "driving
-- off the toes" in prose and then says *resolve those against the movements
-- yourself -- there is no list*. Six weeks of generated plans resolved them
-- wrongly, putting step-ups, lunges, goblet squats and loaded calf raises into
-- leg day, six or seven a week, and the validator saw nothing because it checks
-- only `observedOn`. This is the list.
--
-- # Why a table and not a column on `movements`
--
-- `movements` is append-only, enforced by a trigger, because the app bundles a
-- copy of it and additive-only is what makes a stale bundle harmless. Adding a
-- column and back-filling 40 rows is an UPDATE: the trigger refuses it, and the
-- hard rule in AGENTS.md refuses it louder. A row per (movement, pattern) means
-- a new label is an INSERT, which is the shape the rule asks for. It is also the
-- honest cardinality -- nine movements carry two patterns.
--
-- # Where the labels come from
--
-- `movement-library.json`, seeded by `cmd/dbseed`, not written here. Ruled
-- 2026-09-16: the file is the source of truth while the skill is still writing
-- his weeks, because the skill reads files and cannot query this database. When
-- the skill retires, this table stops being derived and starts being the
-- original. Seeding rather than hard-coding the rows here is what makes that
-- flip a deletion rather than a migration.

BEGIN;

CREATE TABLE movement_load_patterns (
    movement_id  text NOT NULL REFERENCES movements (id),
    -- A closed vocabulary on purpose. An open text column would let a label
    -- that no issue can name be added, which is a label nothing reads: every
    -- one of these nine is named by an open issue's handling or by an exclusion
    -- already in the profile.
    pattern      text NOT NULL CHECK (pattern IN (
        'deep_knee_flexion',
        'knee_extension_open_chain',
        'loaded_ankle',
        'toe_drive',
        'horizontal_press',
        'overhead_press',
        'shoulder_flye',
        'loaded_spinal_hinge',
        'wrist_load'
    )),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (movement_id, pattern)
);

-- Read as "which movements carry this pattern" when a constraint is resolved,
-- and as "what does this movement carry" when a slot is judged. The primary key
-- serves the second; this serves the first.
CREATE INDEX movement_load_patterns_pattern_idx ON movement_load_patterns (pattern);

-- Append-only for the same reason `movements` is: the labels describe rows the
-- app bundles, and a label that can be deleted is a check that can silently
-- stop firing. Removing one is a migration, and it should have to be.
CREATE TRIGGER movement_load_patterns_append_only
    BEFORE UPDATE OR DELETE ON movement_load_patterns
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

COMMIT;
