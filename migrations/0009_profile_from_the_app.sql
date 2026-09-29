-- 0009: the profile can be edited from the app (PUT /v1/profile). Until now
-- re-seeding from user-profile.json was how an edit landed, and it overwrote
-- the row unconditionally; once the app edits it, a re-seed would silently
-- undo him. `source` says who wrote it last, and dbseed only writes a row the
-- file wrote. Every replaced version is kept: one entry is a medical report.
BEGIN;

ALTER TABLE person ADD COLUMN source text NOT NULL DEFAULT 'file'
    CHECK (source IN ('file', 'app'));

CREATE TABLE person_history (
    id          text NOT NULL,
    profile     jsonb NOT NULL,
    source      text NOT NULL,
    replaced_at timestamptz NOT NULL DEFAULT now()
);

COMMIT;
