-- 0002_week_digests_exposures.sql
--
-- `week_digests` is keyed (week, movement_id): one row per movement per week. On
-- a six-day split the same movement is often trained twice in a week, so two
-- exposures can collapse into one row. The key is not widened: the context
-- builder asks "where is this movement now", not "what happened on Thursday",
-- and (week, day, movement) would double the history block for no new
-- information. Instead the collapse is made visible:
--
--   day        the day of the LAST exposure that week, which is the one whose
--              load and reps the row carries.
--   exposures  how many exposures collapsed into this row.
--
-- Notes from every exposure in the week are concatenated rather than replaced,
-- so a pain note on Monday does not disappear because Thursday was quiet.

BEGIN;

ALTER TABLE week_digests
    ADD COLUMN day       int,
    ADD COLUMN exposures int NOT NULL DEFAULT 1;

COMMIT;
