-- 0013_day_log_history.sql
--
-- The app sends a day's log as he goes, so one session can replace its day
-- many times. Each replaced version is kept, and only the day: keeping the
-- whole week on every set would copy the other days dozens of times.

BEGIN;

CREATE TABLE day_log_history (
    week        int   NOT NULL,
    day         int   NOT NULL,
    doc         jsonb NOT NULL,
    replaced_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX day_log_history_day ON day_log_history (week, day);

COMMIT;
