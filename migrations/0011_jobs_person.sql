-- 0011_jobs_person.sql
--
-- A job belongs to a person, so the daily token budget, the one open job and
-- the regenerate limit can be counted per person. There is one person today;
-- every existing job is theirs.

BEGIN;

ALTER TABLE jobs
    ADD COLUMN person_id text NOT NULL DEFAULT 'default';

CREATE INDEX jobs_person_open ON jobs (person_id) WHERE status IN ('queued', 'running');
CREATE INDEX generated_days_created ON generated_days (created_at);

COMMIT;
