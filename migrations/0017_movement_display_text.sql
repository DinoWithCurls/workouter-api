-- 0017_movement_display_text.sql
--
-- movements: display text may be edited; what a stale app bundle depends on may
-- not. `id`, `muscle` and `implements` carry meaning (the key the app and every
-- stored week refer to, the group a movement trains, the ladders it can be
-- loaded with), so those stay append-only, as does the row itself. `name`,
-- `spot_it`, `youtube` and `cues` are text the app only shows, so a corrected
-- cue or a fixed link is an UPDATE, and a stale bundle merely shows the older
-- wording.
--
-- `implements` (the table) and `movement_load_patterns` keep forbid_mutation.

BEGIN;

CREATE FUNCTION movements_forbid_semantic_mutation() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION
            'movements rows are never DELETEd. The app bundles a copy of this '
            'table, and a stale bundle still refers to every id it ever had.'
            USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.muscle IS DISTINCT FROM OLD.muscle
       OR NEW.implements IS DISTINCT FROM OLD.implements
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION
            'movements.id, muscle and implements are append-only: only name, '
            'spot_it, youtube and cues may be UPDATEd. The app bundles a copy of '
            'this table, and a stale bundle depends on what those three mean. '
            'To change one, INSERT a new movement.'
            USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER movements_append_only ON movements;

CREATE TRIGGER movements_display_text_only
    BEFORE UPDATE OR DELETE ON movements
    FOR EACH ROW EXECUTE FUNCTION movements_forbid_semantic_mutation();

COMMIT;
