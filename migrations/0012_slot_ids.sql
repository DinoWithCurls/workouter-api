-- 0012_slot_ids.sql
--
-- Every exercise in a stored plan gets a slotId, so a log can point at the slot
-- it filled instead of at a position. A reorder, a swap or a re-planned day can
-- then never move a logged set onto another exercise.
--
-- A trigger fills them rather than each writer, because three things write
-- plans (the seed, the planner, this migration's backfill) and a plan written
-- without ids is the bug this exists to prevent. Only a missing id is filled:
-- an id, once given, is never changed. Nothing else in the document is touched.

BEGIN;

-- Sortable by when it was made: 12 hex digits of milliseconds, then 12 random.
CREATE FUNCTION slot_id() RETURNS text AS $$
    SELECT lpad(to_hex((extract(epoch FROM clock_timestamp()) * 1000)::bigint), 12, '0')
        || substr(replace(gen_random_uuid()::text, '-', ''), 1, 12)
$$ LANGUAGE sql VOLATILE;

CREATE FUNCTION with_slot_ids(doc jsonb) RETURNS jsonb AS $$
    SELECT CASE WHEN jsonb_typeof(doc->'days') <> 'array' THEN doc ELSE
        jsonb_set(doc, '{days}', COALESCE((
            SELECT jsonb_agg(
                CASE WHEN jsonb_typeof(d->'exercises') <> 'array' THEN d ELSE
                    jsonb_set(d, '{exercises}', COALESCE((
                        SELECT jsonb_agg(
                            CASE WHEN jsonb_typeof(e) = 'object' AND COALESCE(e->>'slotId', '') = ''
                                 THEN e || jsonb_build_object('slotId', slot_id())
                                 ELSE e END
                            ORDER BY ei)
                        FROM jsonb_array_elements(d->'exercises') WITH ORDINALITY AS x(e, ei)), '[]'::jsonb))
                END
                ORDER BY di)
            FROM jsonb_array_elements(doc->'days') WITH ORDINALITY AS y(d, di)), '[]'::jsonb))
    END
$$ LANGUAGE sql VOLATILE;

CREATE FUNCTION fill_slot_ids() RETURNS trigger AS $$
BEGIN
    NEW.doc := with_slot_ids(NEW.doc);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER weeks_plan_slot_ids
    BEFORE INSERT OR UPDATE OF doc ON weeks
    FOR EACH ROW WHEN (NEW.kind = 'plan')
    EXECUTE FUNCTION fill_slot_ids();

-- The plans already stored, migrated ones included: they gain ids and nothing
-- else.
UPDATE weeks SET doc = with_slot_ids(doc) WHERE kind = 'plan';

COMMIT;
