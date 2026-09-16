-- 0007_digest_top_load_and_outgrown.sql
--
-- Two things a history row could not say, both found by calibration on
-- 2026-09-16 as false step-size alarms.
--
-- top_load_kg: the heaviest load carried in the week, on the same implement as
-- the row's exposure. A row describes the week's LAST exposure, so a week with a
-- heavy and a light day of one movement kept only the light one: week 3's lat
-- pulldown was 30 on day 2 and 20 on day 5, the row said 20, and week 4's 35 was
-- read as +75%. A step is measured from the top of what he carried.
--
-- implement_outgrown: the exposure named an implement today's library does not
-- allow for the movement, so `implement` is NULL (0005) and the number is in a
-- basis nobody can vouch for. Week 3's Smith squat was logged as "barbell", 5kg
-- of plates; week 4 counted the 20kg bar and called the same load 25. Without
-- this flag a NULL implement on a one-ladder movement reads as unambiguous.
--
-- Rows are rebuilt rather than backfilled, as in 0003-0005:
-- `go run ./cmd/dbingest`.

BEGIN;

DELETE FROM week_digests;

ALTER TABLE week_digests
    ADD COLUMN top_load_kg numeric(6,2),
    ADD COLUMN implement_outgrown boolean NOT NULL DEFAULT false;

COMMIT;
