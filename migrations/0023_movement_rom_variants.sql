-- 0023_movement_rom_variants.sql
--
-- movements: the ways one movement is done that read differently (a dip upright
-- for triceps or leaning for chest; a cycle upright or recumbent), each with its
-- own label and cues. The app takes the library from GET /v1/library, so the
-- table holds them.
--
-- rom_variants: {variant id: {"label": text, "cues": [text]}}, NULL when a
-- movement has none. default_rom_variant: the variant shown first.
--
-- Both are display text, like `cues`: the 0017 trigger freezes only id, muscle,
-- implements and created_at, so the seed may update them.

BEGIN;

ALTER TABLE movements
    ADD COLUMN rom_variants jsonb,
    ADD COLUMN default_rom_variant text;

COMMIT;
