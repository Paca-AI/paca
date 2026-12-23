-- 000114_add_oauth_redirect_uri_allowlist.sql
-- Lets an instance admin manage the non-loopback redirect URIs accepted by
-- the remote MCP OAuth server (Dynamic Client Registration) without a
-- redeploy. NULL falls back to the OAUTH_REDIRECT_URI_ALLOWLIST env default.

BEGIN;

ALTER TABLE workspace_settings
	ADD COLUMN IF NOT EXISTS oauth_redirect_uri_allowlist JSONB;

COMMIT;
