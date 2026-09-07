-- 0002_week_digests_exposures.sql
--
-- `week_digests` is keyed (week, movement_id) -- "one row per movement per
-- week", as §8 says. On a 6-day Push/Pull/Legs split that key is too narrow by
-- construction: the same movement is trained twice most weeks. Measured on the
-- real history, 122 logged rows collapse into 98 (week, movement) pairs, so 24
-- exposures had nowhere to go.
--
-- The key is not widened. One row per movement per week is what the context
-- builder wants -- widening it to (week, day, movement) doubles the history
-- block for no new information, since the generator asks "where is this
-- movement now", not "what happened on Thursday". Instead the collapse is made
-- visible and deliberate:
--
--   day        the day of the LAST exposure that week, which is the one whose
--              load and reps the row carries. "Last" and not "heaviest": the
--              question is where the movement ended the week, not its best set.
--   exposures  how many exposures collapsed into this row. 1 is the common
--              case; 2 means the row is the second session and the first is
--              represented only through `note`.
--
-- Notes from every exposure in the week are concatenated rather than replaced,
-- because a pain note on Monday must not disappear because Thursday was quiet.
-- That is the one place this collapse could have lost something that matters,
-- and it is the one thing rule 4 reads.

BEGIN;

ALTER TABLE week_digests
    ADD COLUMN day       int,
    ADD COLUMN exposures int NOT NULL DEFAULT 1;

COMMIT;
