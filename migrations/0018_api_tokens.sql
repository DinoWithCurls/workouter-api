-- 0018_api_tokens.sql
--
-- One bearer token per device, so a lost phone is revoked alone. The token is
-- never stored: only its SHA-256, which is enough to look it up because a
-- token is 32 random bytes. A revoked token keeps its row, so the server can
-- tell "no token was ever minted" (local development, open) from "all were
-- revoked" (closed). person_id names the person it acts for, as jobs do.

BEGIN;

CREATE TABLE api_tokens (
    id          text PRIMARY KEY,
    person_id   text NOT NULL DEFAULT 'default',
    name        text NOT NULL CHECK (name <> ''),
    hash        bytea NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at  timestamptz
);

-- A name is free again once its token is revoked.
CREATE UNIQUE INDEX api_tokens_live_name ON api_tokens (name) WHERE revoked_at IS NULL;

COMMIT;
