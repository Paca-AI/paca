-- 000106_add_oauth_clients.sql
-- OAuth 2.1 clients for remote MCP (#906), registered through Dynamic Client
-- Registration (RFC 7591, POST /oauth/register). Only used when
-- OAUTH_ENABLED=true; the table is empty otherwise.
--
-- id is the client_id the server issues (a UUID string). secret_hash is the
-- bcrypt hash of a confidential client's secret, NULL for a public client
-- (token_endpoint_auth_method 'none'); the secret itself is never stored.
--
-- IF NOT EXISTS throughout so this migration is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS oauth_clients (
    id                         TEXT PRIMARY KEY,
    secret_hash                BYTEA,
    name                       TEXT NOT NULL DEFAULT '',
    redirect_uris              TEXT[] NOT NULL,
    grant_types                TEXT[] NOT NULL,
    response_types             TEXT[] NOT NULL,
    scopes                     TEXT[] NOT NULL,
    token_endpoint_auth_method TEXT NOT NULL
        CHECK (token_endpoint_auth_method IN ('none', 'client_secret_basic', 'client_secret_post')),
    created_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- A public client has no secret; a confidential one always has one.
    CONSTRAINT oauth_clients_secret_matches_auth_method
        CHECK ((token_endpoint_auth_method = 'none') = (secret_hash IS NULL))
);

COMMIT;
