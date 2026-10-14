-- 0021: a plan the person pasted in the app. Like 'migrated', the coach never
-- replans it; unlike it, the person may paste over it again.
BEGIN;

ALTER TABLE weeks DROP CONSTRAINT weeks_source_known;
ALTER TABLE weeks ADD CONSTRAINT weeks_source_known
    CHECK (source IN ('migrated', 'generated', 'app', 'pasted'));

COMMIT;
