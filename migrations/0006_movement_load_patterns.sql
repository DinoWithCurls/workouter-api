-- 0006_movement_load_patterns.sql -- what a movement asks of a joint.
--
-- An open issue's handling names things like "deep loaded knee flexion",
-- "open-chain knee extension" and "driving off the toes" in prose. Left to the
-- reader to resolve against the movements, they get resolved wrongly, and the
-- validator saw nothing because it checked only `observedOn`. This table is the
-- list: each movement is labelled with the load patterns it carries, and a
-- constraint resolves to the movements that carry its pattern.
--
-- # Why a table and not a column on `movements`
--
-- `movements` is append-only, enforced by a trigger, because the app bundles a
-- copy of it and additive-only is what makes a stale bundle harmless. Adding a
-- column and back-filling it is an UPDATE, which the trigger refuses. A row per
-- (movement, pattern) means a new label is an INSERT. It is also the honest
-- cardinality: some movements carry two patterns.
--
-- # Where the labels come from
--
-- `movement-library.json`, seeded by `cmd/dbseed`, not written here. Seeding
-- rather than hard-coding the rows keeps the file the source of truth and this
-- table a copy of it.

BEGIN;

CREATE TABLE movement_load_patterns (
    movement_id  text NOT NULL REFERENCES movements (id),
    -- A closed vocabulary on purpose. An open text column would let a label
    -- that nothing reads be added.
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
