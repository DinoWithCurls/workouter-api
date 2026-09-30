-- 0001_init.sql -- the store.
--
-- Six tables. Two are seeded once and never written again (`movements`,
-- `implements`), one holds the person, one holds every week as the document it
-- already is, one holds the single derived thing, and one holds the rules. The
-- write surface is `weeks` and `week_digests`.
--
-- Normalisation buys concurrent writes and integrity across many writers; this
-- system has one writer and one query pattern (build the agent's context), so
-- weeks are stored whole rather than shredded into plan and log tables. A
-- table can be added later with a migration; carrying one that nothing writes
-- to is a permanent tax on every schema change and every reader.

BEGIN;

-- ------------------------------------------------------------- append-only

-- Raised by the triggers below. A separate function so the message is written
-- once and says why, not just no.
CREATE FUNCTION forbid_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION
        '% is append-only: rows may be INSERTed, never UPDATEd or DELETEd. '
        'The app bundles a copy of this table, and additive-only is what makes '
        'a stale bundle harmless. To refine a ladder, INSERT a rung between two '
        'existing ones.', TG_TABLE_NAME
        USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;

-- ------------------------------------------------------------------ the gym

-- Loading ladders. `rungs` is an ordered array of the weights that physically
-- exist on this implement; every prescribed load must land on one. `inverted`
-- marks an assist stack, where a smaller number is a harder set.
--
-- A table rather than jsonb because `rungs` is validated against on every
-- prescribed load, and because it is append-only reference data with the same
-- lifecycle as `movements`: seeded once, never written again.
CREATE TABLE implements (
    id           text PRIMARY KEY,
    label        text NOT NULL,
    basis        text NOT NULL,
    note         text,
    rungs        numeric(6,2)[] NOT NULL DEFAULT '{}',
    beyond_step  numeric(6,2),
    inverted     boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER implements_append_only
    BEFORE UPDATE OR DELETE ON implements
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- The movement library. One row per patternId. `cues`, `spot_it` and `youtube`
-- are stored because the app renders them; the context builder's projection
-- drops all three, because sending them to the model is thousands of tokens of
-- nothing.
--
-- `implements` holds what the gym profile says each movement can be loaded
-- with. It is a text[] and not a join table: the relationship is read only as
-- "what can this movement be loaded with", never in reverse.
CREATE TABLE movements (
    id          text PRIMARY KEY,
    muscle      text NOT NULL,
    name        text NOT NULL,
    implements  text[] NOT NULL DEFAULT '{}',
    spot_it     text,
    youtube     text,
    cues        jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX movements_muscle_idx ON movements (muscle);
CREATE TRIGGER movements_append_only
    BEFORE UPDATE OR DELETE ON movements
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- --------------------------------------------------------------- the person

-- One row today. It has an id anyway, because a table that ends up keyed on a
-- device or an account starts as a table with one row in it.
--
-- The profile is kept whole and unshredded: its shape still moves, and
-- extracting a column is a decision that the field will not change.
CREATE TABLE person (
    id           text PRIMARY KEY,
    profile      jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- ------------------------------------------------------------------ a week

-- Every plan and every log, as the document it already is.
--
-- A document that is always written whole and always read whole is not shredded
-- into plan, slot, log and set tables. The one query across the grain, "the
-- last 3 exposures of this movement", is served by `week_digests`.
--
-- `doc` is the verbatim document, not a re-marshal of a Go struct: a struct
-- round-trip silently drops every field the struct does not know about.
--
-- `source` says where a document came from: 'migrated' for weeks that were
-- actually trained, 'generated' for anything this system writes. Comparing the
-- two is unanswerable if the store cannot tell them apart.
CREATE TABLE weeks (
    week        int  NOT NULL,
    kind        text NOT NULL,
    source      text NOT NULL DEFAULT 'generated',
    doc         jsonb NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (week, kind),
    CONSTRAINT weeks_week_positive CHECK (week > 0),
    CONSTRAINT weeks_kind_known   CHECK (kind IN ('plan', 'log')),
    CONSTRAINT weeks_source_known CHECK (source IN ('migrated', 'generated'))
);

-- ---------------------------------------------------------------- distilled

-- The one derived table, and the only place in this schema where a row can be
-- WRONG rather than merely missing: its columns are computed once at ingest,
-- with the note in hand. Recomputing them at read time would run the classifier
-- inside every generation request, against a note that may have been edited
-- since. `digest_version` makes a row from an older rule recognisable instead
-- of silently trusted.
--
-- It also caps growth: history limited to a few exposures per movement stays
-- small however many weeks are stored.
CREATE TABLE week_digests (
    week                 int  NOT NULL,
    movement_id          text NOT NULL REFERENCES movements (id),
    carried_load_kg      numeric(6,2),
    reps                 int[] NOT NULL DEFAULT '{}',
    difficulty           text,
    note                 text,
    prescribed_weight_kg numeric(6,2),
    prescribed_reps      text,
    -- Why the load came down, at this migration: none, pain_override,
    -- consolidate_explicit or consolidate_inferred. Replaced by `dropped` in
    -- 0004. A CHECK rather than a lookup table.
    drop_class           text NOT NULL DEFAULT 'none',
    -- 15/12/10 is ordinary fatigue inside a correct prescription; 15/8/5 is a
    -- collapse. The drop alone does not separate them.
    rep_slope            numeric(6,3),
    digest_version       int NOT NULL DEFAULT 1,
    computed_at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (week, movement_id),
    CONSTRAINT week_digests_difficulty_known
        CHECK (difficulty IS NULL OR difficulty IN ('easy', 'moderate', 'hard')),
    CONSTRAINT week_digests_drop_class_known
        CHECK (drop_class IN ('none', 'pain_override',
                              'consolidate_explicit', 'consolidate_inferred'))
);
CREATE INDEX week_digests_movement_idx ON week_digests (movement_id, week DESC);

-- ------------------------------------------------------------------- rules

-- Rule rows, versioned. Assembled server-side and sent whole; never fetched by
-- the model. A rule the model did not think to fetch fails silently and
-- unreproducibly. The running system currently reads RULES_OF_CREATION.md
-- instead; this table holds rules once they are stored.
CREATE TABLE rules (
    id           text NOT NULL,
    version      int  NOT NULL,
    section      text NOT NULL,
    body         text NOT NULL,
    -- Ordering within the assembled prompt. Explicit, because insertion order
    -- is not an order anybody chose.
    sort_order   int  NOT NULL DEFAULT 0,
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, version)
);
-- At most one active version of any rule. Two would be a prompt that silently
-- contains a rule twice.
CREATE UNIQUE INDEX rules_one_active ON rules (id) WHERE active;

COMMIT;
