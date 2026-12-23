-- 000114_add_agent_allowed_trigger_types.sql
-- Per-agent trigger policy (https://github.com/Paca-AI/paca/issues/1138):
-- which conversation trigger types may start a turn for an agent.
--
--   * agents.allowed_trigger_types JSONB, NULL by default. NULL means every
--     trigger type is allowed, which is what every existing agent keeps. A
--     JSON array (for example ["task_assigned","chat_message"]) is an
--     allowlist; an empty array disables every trigger. The known values are
--     task_assigned, comment_mention, description_write, automation_message
--     and chat_message, validated by the API (agentdom.ValidateTriggerTypes).
--   * The check keeps the column NULL or a JSON array, so a malformed policy
--     fails at write time instead of being read back as "nothing allowed".

ALTER TABLE agents
    ADD COLUMN allowed_trigger_types JSONB;

ALTER TABLE agents
    ADD CONSTRAINT ck_agents_allowed_trigger_types_array
    CHECK (allowed_trigger_types IS NULL OR jsonb_typeof(allowed_trigger_types) = 'array');
