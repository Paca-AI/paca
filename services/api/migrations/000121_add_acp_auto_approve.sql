-- 000121_add_acp_auto_approve.sql
-- Whether an ACP agent's permission requests are approved by the bridge (the
-- default, and the only behaviour so far) or answered by a person in the
-- conversation. Ignored for other agent types.

ALTER TABLE agents
    ADD COLUMN acp_auto_approve BOOLEAN NOT NULL DEFAULT true;
