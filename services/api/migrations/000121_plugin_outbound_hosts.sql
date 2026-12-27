-- 000121_plugin_outbound_hosts.sql
-- Hosts a plugin may call, or asks to call, beyond the ones its manifest names.
-- An administrator approves each. Uninstalling the plugin removes them.

CREATE TABLE IF NOT EXISTS plugin_outbound_hosts (
    plugin_id    UUID        NOT NULL REFERENCES plugins (id) ON DELETE CASCADE,
    host         TEXT        NOT NULL,
    reason       TEXT        NOT NULL DEFAULT '',
    status       TEXT        NOT NULL CHECK (status IN ('pending', 'approved')),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    approved_at  TIMESTAMPTZ,
    PRIMARY KEY (plugin_id, host)
);
