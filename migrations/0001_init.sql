-- 0001_init.sql -- the store, as designed in docs/generation-design.md §7.
--
-- Postgres is authoritative as of 2026-09-01. The app's bundled copy of the
-- library is downstream, not a peer, and that is only safe because `movements`
-- and `implements` change additively: rows are appended, never rewritten, so a
-- stale bundle can be MISSING something new but never WRONG about something
-- old. That rule is enforced here by a trigger rather than left to discipline,
-- because it is exactly the kind of rule that holds until the one evening
-- somebody fixes a typo with an UPDATE.
--
-- `issues` is deliberately absent. It is deferred (§9) until week 6 is trained,
-- and the space is left for it: nothing below assumes pain state exists, and
-- adding it later is a new migration, not a rewrite.

BEGIN;

-- ---------------------------------------------------------------- vocabulary

-- The three day types. A domain rather than a Postgres enum: adding a value to
-- an enum is a schema change, and this list is a property of his split, which
-- is data.
CREATE TABLE day_kinds (
    kind text PRIMARY KEY
);
INSERT INTO day_kinds (kind) VALUES ('push'), ('pull'), ('legs'), ('rest');

-- How a load moved, and why -- the ingest classifier's output (§8).
-- What separates the three drop cases is the note, not the number.
CREATE TABLE drop_classes (
    class text PRIMARY KEY,
    meaning text NOT NULL
);
INSERT INTO drop_classes (class, meaning) VALUES
    ('none',                  'the load did not come down'),
    ('pain_override',         'a body part was named: rule 4. Scoped to the body part, so it crosses movements'),
    ('consolidate_explicit',  'he said hold'),
    ('consolidate_inferred',  'nothing was said. Silence is legal input; the design does not get to demand a reason');

-- What a slot is for, which is what fixes the rep-target bug structurally
-- (§6). Code assigns the intent from slot position and hands over the rep band
-- it implies, so the model is never asked to make the pairing and cannot get
-- it wrong.
CREATE TABLE slot_intents (
    intent      text PRIMARY KEY,
    rep_low     int  NOT NULL,
    rep_high    int  NOT NULL,
    CONSTRAINT rep_band_ordered CHECK (rep_low < rep_high)
);
INSERT INTO slot_intents (intent, rep_low, rep_high) VALUES
    ('anchor',    6, 10),
    ('accessory', 10, 12),
    ('isolation', 12, 15);

-- ------------------------------------------------------------- append-only

-- Raised by the trigger below. A separate function so the message is written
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
CREATE TABLE movements (
    id          text PRIMARY KEY,
    muscle      text NOT NULL,
    name        text NOT NULL,
    spot_it     text,
    youtube     text,
    cues        jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX movements_muscle_idx ON movements (muscle);
CREATE TRIGGER movements_append_only
    BEFORE UPDATE OR DELETE ON movements
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- gym-profile.movements, absorbed. One file modelled as two was a known defect
-- (§7): the library says what a movement IS, the gym profile said how it can be
-- loaded HERE, and the join between them lived in neither.
CREATE TABLE movement_implements (
    movement_id   text NOT NULL REFERENCES movements (id),
    implement_id  text NOT NULL REFERENCES implements (id),
    PRIMARY KEY (movement_id, implement_id)
);
CREATE TRIGGER movement_implements_append_only
    BEFORE UPDATE OR DELETE ON movement_implements
    FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- --------------------------------------------------------------- the person

-- One row today. It has an id anyway, because every table that ends up keyed
-- on a device or an account starts as a table with one row in it, and adding
-- the key later means touching every foreign key at once.
CREATE TABLE person (
    id                  text PRIMARY KEY,
    height_cm           numeric(5,1),
    weight_kg           numeric(5,1),
    training_age        text,
    goals               jsonb NOT NULL DEFAULT '[]'::jsonb,
    days_per_week       int,
    split               jsonb NOT NULL DEFAULT '[]'::jsonb,
    session_budget      jsonb NOT NULL DEFAULT '{}'::jsonb,
    excluded_movements  jsonb NOT NULL DEFAULT '[]'::jsonb,
    ruled_out_equipment jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- The remainder of user-profile.json, kept verbatim and unread by the
    -- context builder. It is his data; dropping a key at migration because
    -- nothing consumes it yet is how the one entry that mattered goes missing.
    raw_profile         jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at          timestamptz NOT NULL DEFAULT now()
);

-- Body weight over time. `setWeekMeta` has been implemented with zero callers,
-- so the weight-trend rule has never had data (§12). The table exists so the
-- rule has somewhere to read from the day the input lands.
CREATE TABLE bodyweight_log (
    person_id   text NOT NULL REFERENCES person (id),
    week        int  NOT NULL,
    weight_kg   numeric(5,1) NOT NULL,
    recorded_at date NOT NULL DEFAULT current_date,
    PRIMARY KEY (person_id, week)
);

-- ----------------------------------------------------------------- the plan

-- What was PRESCRIBED. This is the table that fixes the rotation oscillation
-- defect: until now the generator has only ever known what was logged, never
-- what it last chose, so a movement that was prescribed and skipped looked
-- identical to one that was never prescribed at all.
CREATE TABLE plans (
    week          int PRIMARY KEY,
    phase         text,
    generated_at  date,
    coach_notes   text,
    -- 'migrated' for weeks 1-6, 'generated' for anything this system writes.
    -- Milestone 1's whole question is a comparison between the two, and it is
    -- unanswerable if they are indistinguishable in the store.
    source        text NOT NULL DEFAULT 'generated',
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT plans_week_positive CHECK (week > 0),
    CONSTRAINT plans_source_known CHECK (source IN ('migrated', 'generated'))
);

CREATE TABLE plan_slots (
    id                bigserial PRIMARY KEY,
    week              int  NOT NULL REFERENCES plans (week) ON DELETE CASCADE,
    day_number        int  NOT NULL,
    day_kind          text REFERENCES day_kinds (kind),
    -- The label as written. Weeks 1-2 used descriptive labels ("Chest &
    -- Triceps", "Legs & Core") before the split settled into Push/Pull/Legs;
    -- day_kind is the normalised reading and this is what it was normalised
    -- from. Keeping both means a wrong mapping is visible instead of lost.
    day_label         text,
    slot_index        int  NOT NULL,
    movement_id       text NOT NULL REFERENCES movements (id),
    implement_id      text REFERENCES implements (id),
    intent            text REFERENCES slot_intents (intent),
    target_sets       int,
    target_reps       text,
    target_weight_kg  numeric(6,2),
    rest_seconds      int,
    notes             text,
    UNIQUE (week, day_number, slot_index),
    CONSTRAINT plan_slots_day_range CHECK (day_number BETWEEN 1 AND 7)
);
CREATE INDEX plan_slots_movement_idx ON plan_slots (movement_id, week DESC);

-- ------------------------------------------------------------------ the log

-- What happened. Written by the app, no model involved.
CREATE TABLE logs (
    week        int PRIMARY KEY,
    logged_at   date,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT logs_week_positive CHECK (week > 0)
);

-- §7 draws logs 1:N log_sets. There is a level between them: `completed`,
-- `difficulty` and the note belong to the exercise, not to a set, and the note
-- is what the load-drop classifier keys on (§8). Collapsing the two levels
-- would mean storing the classifier's only input three times per exercise.
CREATE TABLE log_exercises (
    id                bigserial PRIMARY KEY,
    week              int  NOT NULL REFERENCES logs (week) ON DELETE CASCADE,
    day_number        int  NOT NULL,
    movement_id       text NOT NULL REFERENCES movements (id),
    -- The EFFECTIVE implement (§12). 62 of 74 logged rows do not say what
    -- their number means; the rung check cannot work until they do. Nullable
    -- because the history being migrated genuinely does not know.
    implement_id      text REFERENCES implements (id),
    performed_order   int,
    target_sets       int,
    target_reps       text,
    target_weight_kg  numeric(6,2),
    completed         boolean NOT NULL DEFAULT true,
    -- Answers the open question in §12: `completed: false` IS reachable and
    -- HAS been written -- seven rows across weeks 1-5. But the app also writes
    -- "couldn't complete" into `difficulty`, six times, and in two of those it
    -- left `completed` true. Two channels saying overlapping things, and they
    -- disagree. Both are stored as found rather than reconciled at migration:
    -- guessing which one he meant is exactly the judgment this table exists to
    -- keep out of the data.
    could_not_complete boolean NOT NULL DEFAULT false,
    -- Finished, but not counted -- a machine was busy, the work happened
    -- elsewhere. Three rows. It is NOT "could not finish", and conflating the
    -- two would feed the slope classifier a collapse that never happened.
    completed_without_sets boolean NOT NULL DEFAULT false,
    difficulty        text,
    notes             text,
    -- A guessed target in the same field as a prescribed one means the
    -- generator reads a guess as a prescription (§12).
    unplanned         boolean NOT NULL DEFAULT false,
    UNIQUE (week, day_number, movement_id),
    -- Three values, not four. "couldn't complete" is an outcome, not a
    -- difficulty, and it lives in could_not_complete above; leaving it in this
    -- column would mean a session he could not finish has no difficulty at all
    -- while looking as though it does.
    CONSTRAINT log_exercises_difficulty_known
        CHECK (difficulty IS NULL OR difficulty IN ('easy', 'moderate', 'hard'))
);
CREATE INDEX log_exercises_movement_idx ON log_exercises (movement_id, week DESC);

CREATE TABLE log_sets (
    exercise_id  bigint NOT NULL REFERENCES log_exercises (id) ON DELETE CASCADE,
    set_index    int    NOT NULL,
    weight_kg    numeric(6,2),
    reps         int    NOT NULL,
    PRIMARY KEY (exercise_id, set_index)
);

-- Day-level free text. The load-drop classifier reads the note, so the note
-- input is infrastructure, not a nicety (§12). Week-level `generalNotes`
-- retires into this.
CREATE TABLE log_day_notes (
    week        int  NOT NULL REFERENCES logs (week) ON DELETE CASCADE,
    day_number  int  NOT NULL,
    notes       text NOT NULL,
    PRIMARY KEY (week, day_number)
);

-- ---------------------------------------------------------------- distilled

-- The growth cap. History is capped at 3 exposures per movement today; left
-- uncapped it is far past the gate by week 40. Distil once when a log lands,
-- keep provenance, and never summarise at read time (§8).
CREATE TABLE week_digests (
    week                int  NOT NULL REFERENCES logs (week) ON DELETE CASCADE,
    movement_id         text NOT NULL REFERENCES movements (id),
    carried_load_kg     numeric(6,2),
    reps                int[] NOT NULL DEFAULT '{}',
    difficulty          text,
    note                text,
    prescribed_weight_kg numeric(6,2),
    prescribed_reps     text,
    drop_class          text NOT NULL DEFAULT 'none' REFERENCES drop_classes (class),
    -- 15/12/10 is ordinary fatigue inside a correct prescription; 15/8/5 is a
    -- collapse. The drop alone does not separate them (§8.3).
    rep_slope           numeric(6,3),
    -- Bumped when the distillation logic changes, so a digest computed by an
    -- older rule is recognisable rather than silently trusted.
    digest_version      int NOT NULL DEFAULT 1,
    computed_at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (week, movement_id)
);
CREATE INDEX week_digests_movement_idx ON week_digests (movement_id, week DESC);

-- Consolidation is a movement sitting at a rung, which is mechanical and
-- computed at ingest -- not an issue and not a judgment (§7). Exit is rule 3:
-- logged at that load, reps in range, not rated hard, twice -> advance.
CREATE TABLE ladder_state (
    movement_id    text NOT NULL REFERENCES movements (id),
    implement_id   text NOT NULL REFERENCES implements (id),
    rung_kg        numeric(6,2) NOT NULL,
    exposures      int  NOT NULL DEFAULT 0,
    qualifying     int  NOT NULL DEFAULT 0,
    consolidating  boolean NOT NULL DEFAULT false,
    first_week     int,
    last_week      int,
    PRIMARY KEY (movement_id, implement_id, rung_kg),
    CONSTRAINT ladder_state_counts_sane CHECK (qualifying <= exposures)
);

-- ------------------------------------------------------------------- rules

-- Rule rows, versioned. Assembled server-side and sent whole; never fetched by
-- the model. A rule the model did not think to fetch fails silently and
-- unreproducibly, which is the one failure shape this design will not accept.
CREATE TABLE rules (
    id           text NOT NULL,
    version      int  NOT NULL,
    section      text NOT NULL,
    body         text NOT NULL,
    -- Ordering within the assembled prompt. Explicit, because block order is
    -- load-bearing for prefix caching and must not depend on insertion order.
    sort_order   int  NOT NULL DEFAULT 0,
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (id, version)
);
-- At most one active version of any rule. Two would be a prompt that silently
-- contains a rule twice, in an order nobody chose.
CREATE UNIQUE INDEX rules_one_active ON rules (id) WHERE active;

COMMIT;
