-- 0024_drop_rules.sql
--
-- rules: created in 0001 for rules once they were stored, and never written or
-- read. The rules are assembled server-side from RULES_OF_CREATION.md and sent
-- whole, so the table was a second place a rule could live and drift.
--
-- Dropping the table drops its index, rules_one_active.

BEGIN;

DROP TABLE rules;

COMMIT;
