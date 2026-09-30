-- 0005_digest_implement.sql
--
-- What the number on a history line means. `carried_load_kg` has never said
-- which implement it was lifted on, and for a movement that can be loaded more
-- than one way that is the difference between two unrelated numbers: 7.5 is one
-- dumbbell on incline_chest_press and not a setting its pin stack has. The
-- rules tell the agent to keep the implement the history shows, so the history
-- has to show one.
--
-- The column holds what was RECORDED for the row's exposure: the implement the
-- log names, else the one the plan named, because the app shows the plan's
-- until another is tapped. NULL when neither said, and NULL when what was
-- recorded is an implement today's library no longer allows for that movement,
-- because history is read in the current library. NULL is not a guess stored as
-- a fact; the renderer reads it as the movement's first listed implement, which
-- is what the app falls back to.
--
-- Rows are rebuilt rather than backfilled, as in 0003 and 0004:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN implement text REFERENCES implements (id);

COMMIT;
