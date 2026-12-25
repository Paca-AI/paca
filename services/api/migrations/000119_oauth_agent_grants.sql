-- 000119_oauth_agent_grants.sql
-- OAuth grants that act as an agent (the "agent" scope, used by `paca agent
-- login`). account_id may now name any account, an agent's included, and
-- granted_by names the user who approved such a grant; it is NULL for a
-- user's own grant. The user sees and revokes both in their connected apps.
--
-- Safe to re-run.

BEGIN;

ALTER TABLE oauth_tokens DROP CONSTRAINT IF EXISTS oauth_tokens_account_id_fkey;
ALTER TABLE oauth_tokens
    ADD CONSTRAINT oauth_tokens_account_id_fkey
    FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE;

ALTER TABLE oauth_tokens
    ADD COLUMN IF NOT EXISTS granted_by UUID REFERENCES users (id) ON DELETE CASCADE;

CREATE INDEX IF NOT EXISTS idx_oauth_tokens_granted_by
    ON oauth_tokens (granted_by) WHERE granted_by IS NOT NULL;

COMMIT;
