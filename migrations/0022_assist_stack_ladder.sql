-- 0022_assist_stack_ladder.sql
--
-- implements: the one correction the append-only rule allows. The assist stack
-- was seeded with a guessed ladder (5, then +5, no top) before anyone had read
-- the machine. The machine runs 7.5 to 97.5 in steps of 7.5 and ends there.
-- Adding rungs could not fix it: the guessed ones would stay legal. So this
-- row is rewritten once, with forbid_mutation lifted for this statement only.
--
-- On a fresh database the row does not exist yet; the seed inserts it from the
-- gym profile, which carries the same ladder.

BEGIN;

ALTER TABLE implements DISABLE TRIGGER implements_append_only;

UPDATE implements
SET rungs = '{7.5,15,22.5,30,37.5,45,52.5,60,67.5,75,82.5,90,97.5}',
    beyond_step = NULL,
    note = 'One machine for assisted pull-ups, chin-ups and dips. A first session '
           'starts high, at half to three-quarters of bodyweight, and comes down '
           'one step at a time once the reps are beaten. The stack runs 7.5 to '
           '97.5 in steps of 7.5, and nothing lies beyond 97.5.'
WHERE id = 'assist_stack';

ALTER TABLE implements ENABLE TRIGGER implements_append_only;

COMMIT;
