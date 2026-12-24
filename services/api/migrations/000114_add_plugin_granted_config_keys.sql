-- 000114_add_plugin_granted_config_keys.sql
-- The restricted config keys (today only ENCRYPTION_KEY) an administrator has
-- approved for each plugin. Before this, a built-in list decided it; the plugins
-- on that list keep their access so installed ones go on working.

ALTER TABLE plugins
    ADD COLUMN IF NOT EXISTS granted_config_keys JSONB NOT NULL DEFAULT '[]'::jsonb;

UPDATE plugins
   SET granted_config_keys = '["ENCRYPTION_KEY"]'::jsonb
 WHERE name IN ('com.paca.github', 'com.paca.gitlab', 'com.paca.smtp', 'com.paca.webhook')
   AND manifest -> 'backend' -> 'allowedConfigKeys' ? 'ENCRYPTION_KEY';
