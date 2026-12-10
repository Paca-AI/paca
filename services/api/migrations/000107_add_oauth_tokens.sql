-- 000107_add_oauth_tokens.sql
-- OAuth 2.1 grants for remote MCP (#906): one row per authorization code,
-- PKCE request, access token and refresh token that the fosite provider
-- issues. Only used when OAUTH_ENABLED=true; the table is empty otherwise.
--
-- signature is the HMAC signature half of the token (fosite's HMAC-SHA512/256
-- strategy); the token itself is never stored, so a copy of this table
-- cannot be replayed. A PKCE row shares its authorization code's signature,
-- hence the (kind, signature) key. request_id groups every row of one grant,
-- so revoking or replaying a token can remove the whole family.
--
-- form_data and session_data hold fosite's sanitized request form and the
-- session (subject, expiry times); neither carries a code, verifier, secret
-- or token. last_used_at is touched when an access token authenticates.
--
-- IF NOT EXISTS throughout so this migration is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS oauth_tokens (
    kind             TEXT        NOT NULL
        CHECK (kind IN ('authorize_code', 'pkce', 'access_token', 'refresh_token')),
    signature        TEXT        NOT NULL,
    request_id       TEXT        NOT NULL,
    client_id        TEXT        NOT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
    account_id       UUID        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    requested_at     TIMESTAMPTZ NOT NULL,
    expires_at       TIMESTAMPTZ NOT NULL,
    scopes           TEXT[]      NOT NULL,
    granted_scopes   TEXT[]      NOT NULL,
    audience         TEXT[]      NOT NULL,
    granted_audience TEXT[]      NOT NULL,
    form_data        JSONB       NOT NULL,
    session_data     JSONB       NOT NULL,
    active           BOOLEAN     NOT NULL DEFAULT TRUE,
    last_used_at     TIMESTAMPTZ,
    PRIMARY KEY (kind, signature)
);

CREATE INDEX IF NOT EXISTS idx_oauth_tokens_request ON oauth_tokens (request_id, kind);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_account_client ON oauth_tokens (account_id, client_id);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_expires_at ON oauth_tokens (expires_at);

COMMIT;
