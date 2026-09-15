-- 0005_digest_implement.sql
--
-- What the number on a history line means. `carried_load_kg` has never said
-- which implement it was lifted on, and for the 22 movements that can be loaded
-- more than one way that is the difference between two unrelated numbers: 7.5
-- is one dumbbell on incline_chest_press and not a setting its pin stack has.
-- RULES_OF_CREATION.md tells agent 1 to keep the implement his history shows,
-- and no history line showed one -- the same shape as rule 5 and
-- `performedOrder`, a rule whose evidence never reached the reader.
--
-- The column holds what was RECORDED for the row's exposure: the implement the
-- log names, else the one the plan named, because the app puts the plan's in
-- front of him until he taps another. NULL when neither said -- and NULL when
-- what was recorded is an implement today's library no longer allows for that
-- movement, because history is read in the current library: week 3 calls a
-- Smith squat "barbell", from before the Smith got its own implement on
-- 2026-07-26. NULL is not a guess stored as a fact; the renderer reads it as the
-- movement's first listed implement, which is what the app falls back to, and
-- which has not changed for any movement since that same day.
--
-- Rows are rebuilt rather than backfilled, as in 0003 and 0004:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN implement text REFERENCES implements (id);

COMMIT;
