-- 0009: the profile can be edited from the app (PUT /v1/profile). Re-seeding
-- from user-profile.json used to overwrite the row unconditionally; once the
-- app edits it, a re-seed would silently undo the edit. `source` says who wrote
-- it last, and dbseed only writes a row the file wrote. Every replaced version
-- is kept.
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
