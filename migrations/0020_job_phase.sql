-- 0020_job_phase.sql
--
-- The kind of week a job was started for. He picks it when he starts the week:
-- "build" is a normal week, "ease" a lighter one (lighter loads, 2-3 sets,
-- 12-15+ reps, effort about 5-6 of 10). The planner reads it off the job and
-- stores it in the week's plan with the first day, so the plan records what
-- the week is. Null is not chosen: the job plans the week as a normal one.

BEGIN;

ALTER TABLE jobs ADD COLUMN phase text CHECK (phase IN ('build', 'ease'));

COMMIT;
