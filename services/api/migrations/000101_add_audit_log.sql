-- Administrative audit log.
--
-- One row per attempt to change something through the administration API
-- (/api/v1/admin/*): users, roles and who holds them, service accounts and
-- their keys, global agents, instance settings, login security, SSO providers
-- and plugins. Successful, refused (403) and failed attempts by an
-- authenticated caller are all recorded, so the log answers both "who changed
-- this" and "who tried to". Unauthenticated requests are not: they name
-- nobody, and anyone on the network could fill an append-only table with them.
--
-- The project-level `activities` table already covers task and document
-- changes; this table covers what had no record at all.
--
-- Rows are written by the httpmw.Audit middleware after the handler returns.
-- actor_account_id is not a foreign key on purpose: an audit row must outlive
-- the account it names. The reader joins accounts for the display name, which
-- still resolves for soft-deleted accounts.
CREATE TABLE IF NOT EXISTS audit_log (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    occurred_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Who. Nullable only so a row can never be lost to a missing principal.
    actor_account_id UUID,
    actor_kind       TEXT        NOT NULL DEFAULT '',
    auth_method      TEXT        NOT NULL DEFAULT '',
    -- What: "<resource>:<verb>", derived from the route, e.g.
    -- "users.roles:replace" for PUT /admin/users/{userId}/roles.
    action           TEXT        NOT NULL,
    resource         TEXT        NOT NULL,
    -- The id the route names (its last URL parameter), when there is one.
    target_id        TEXT        NOT NULL DEFAULT '',
    http_method      TEXT        NOT NULL,
    route            TEXT        NOT NULL,
    status           INT         NOT NULL,
    outcome          TEXT        NOT NULL CHECK (outcome IN ('success', 'denied', 'failed')),
    ip               TEXT        NOT NULL DEFAULT '',
    user_agent       TEXT        NOT NULL DEFAULT '',
    request_id       TEXT        NOT NULL DEFAULT '',
    -- The JSON request body with secret-looking values redacted, or NULL when
    -- the request had no JSON body or it was too large to keep.
    request          JSONB
);

-- Newest-first listing and its keyset pagination.
CREATE INDEX IF NOT EXISTS idx_audit_log_occurred ON audit_log (occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor ON audit_log (actor_account_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_log_resource ON audit_log (resource, occurred_at DESC);

-- Append-only: an audit row is never edited or removed through SQL the
-- application runs. Retention, if it is ever wanted, has to be a deliberate
-- operator action that drops this trigger first.
CREATE OR REPLACE FUNCTION audit_log_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only';
END;
$$;

DROP TRIGGER IF EXISTS audit_log_no_update_delete ON audit_log;
CREATE TRIGGER audit_log_no_update_delete
    BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();

DROP TRIGGER IF EXISTS audit_log_no_truncate ON audit_log;
CREATE TRIGGER audit_log_no_truncate
    BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
