-- 0016_bodyweight_readings.sql
--
-- Bodyweight readings, one per moment measured. They are not in the profile:
-- the profile goes whole into every planning turn, so a list that only grows
-- would cost tokens on every plan. The profile keeps the latest reading as
-- body.weightKg; the rest are here for the person to see the trend.
--
-- The time measured is the key, so a reading sent twice (a retry after a
-- dropped connection) is stored once.

BEGIN;

CREATE TABLE bodyweight_readings (
    person_id   text        NOT NULL REFERENCES person (id),
    measured_at timestamptz NOT NULL,
    kg          numeric(4, 1) NOT NULL CHECK (kg BETWEEN 20 AND 300),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_id, measured_at)
);

COMMIT;
