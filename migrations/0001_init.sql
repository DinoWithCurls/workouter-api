-- 0001_init.sql -- the store, cut to size on 2026-09-07.
--
-- This file replaced a 17-table version that had never been applied. The
-- reasoning is in ../workouter/docs/decisions.md (2026-09-07); the short form
-- is that normalisation buys concurrent writes, integrity across many writers
-- and unpredictable queries at scale, and this system has one user, one
-- writer, no concurrency, ~74 logged rows and exactly one query pattern:
-- build a prompt. We were paying the whole price and collecting none of it.
--
-- Six tables. Two are seeded once and never written again (`movements`,
-- `implements`), one holds the person, one holds every week as the document
-- it already is, one holds the single genuinely-derived thing, and one holds
-- the rules. The write surface is `weeks` and `week_digests`. That is all.
--
-- Deferred on purpose, each to its own later migration, each with a trigger
-- that says when it is allowed back:
--
--   `issues`         resolved pain state (§9). When week 6 is trained.
--   `ladder_state`   a fold over history. When the app sends the effective
--                    implement -- 107 of 122 logged rows cannot enter it until
--                    then, so today it would be an empty table with a CHECK.
--   `bodyweight_log` when the app calls setWeekMeta even once. It never has.
--   plan/log shredding  when a query needs a grain `weeks` cannot answer, and
--                    a Go loop over 74 rows is no longer the right answer.
--
-- Adding a table later is a migration. Carrying one that nothing writes to is
-- a permanent tax on every schema change, every seed, and every reader trying
-- to work out which tables matter. The order of those costs is the whole
-- argument.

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
-- Nine rows. It stays a table rather than folding into the gym profile as
-- jsonb because `rungs` is validated against on every prescribed load, and
-- because it is append-only reference data with exactly the same lifecycle as
-- `movements`. It adds no write surface: seeded once, never written again.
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
-- are stored because the file has them and the app renders them; the context
-- builder's projection drops all three, because sending them to the model is
-- ~8.7k tokens of nothing.
--
-- `implements` absorbs gym-profile.movements -- the §7 "one file modelled as
-- two" defect. It is a text[] and not a join table: the relationship is read
-- only ever as "what can this movement be loaded with", never in reverse, and
-- a 72-row table does not need an index to answer that.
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

-- One row today. It has an id anyway, because every table that ends up keyed
-- on a device or an account starts as a table with one row in it.
--
-- The profile is kept whole and unshredded. The previous version pulled out
-- nine columns and then kept the rest in `raw_profile` anyway; nothing read
-- the nine, the shape of this file is still moving (openIssues was reshaped on
-- 2026-08-11), and one entry in it is a live medical report. Extracting a
-- column is a decision that it will not change. That is not true of any field
-- in here yet.
CREATE TABLE person (
    id           text PRIMARY KEY,
    profile      jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- ------------------------------------------------------------------ a week

-- Every plan and every log, as the document it already is on disk.
--
-- This one table replaces six: plans, plan_slots, logs, log_exercises,
-- log_sets and log_day_notes. Those existed to shred a document that is
-- always written whole, always read whole, and never queried across the grain
-- -- except by the context builder, which wants "the last 3 exposures of this
-- movement" and gets it from a loop over 74 rows in microseconds.
--
-- `doc` is the file's bytes, not a re-marshal of a Go struct. A struct
-- round-trip silently drops every field the struct does not know about, and
-- the fields this schema does not know about yet are precisely the ones the
-- app still owes (day notes, the effective implement). Storing verbatim means
-- they arrive the day the app sends them, rather than being discarded on the
-- way in by a type written before they existed.
--
-- `source` is what makes milestone 1 answerable: 'migrated' for the six weeks
-- he trained, 'generated' for anything this system writes. The whole question
-- is a comparison between the two, and it is unanswerable if the store cannot
-- tell them apart.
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
-- WRONG rather than merely missing. It survives the cut on provenance, not on
-- tokens: `drop_class` and `rep_slope` are the ingest classifier's JUDGEMENTS,
-- made once with the note in hand. Recomputing them at read time would run the
-- classifier inside every generation request, against a note that may have
-- been edited since. `digest_version` is what makes a judgement from an older
-- rule recognisable instead of silently trusted.
--
-- The growth cap (§8) is the second reason and the weaker one today: history
-- capped at 3 exposures per movement is fine at week 5 and far past the gate
-- by week 40.
CREATE TABLE week_digests (
    week                 int  NOT NULL,
    movement_id          text NOT NULL REFERENCES movements (id),
    carried_load_kg      numeric(6,2),
    reps                 int[] NOT NULL DEFAULT '{}',
    difficulty           text,
    note                 text,
    prescribed_weight_kg numeric(6,2),
    prescribed_reps      text,
    -- What separates the three drop cases is the note, not the number. A CHECK
    -- rather than a lookup table: four values that change when the classifier
    -- changes, which is a code change and therefore already a migration.
    --   none                  the load did not come down
    --   pain_override         a body part was named: rule 4, scoped to the
    --                         body part, so it crosses movements
    --   consolidate_explicit  he said hold
    --   consolidate_inferred  nothing was said. Silence is legal input; the
    --                         design does not get to demand a reason
    drop_class           text NOT NULL DEFAULT 'none',
    -- 15/12/10 is ordinary fatigue inside a correct prescription; 15/8/5 is a
    -- collapse. The drop alone does not separate them (§8.3).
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
-- unreproducibly, which is the one failure shape this design will not accept.
--
-- Phase 4, and deliberately last: §5 says its content shrinks before it is
-- written. The table is here because it costs one CREATE TABLE and the
-- alternative is a migration on the day the rules are ready.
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
