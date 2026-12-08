-- 000105_add_conversation_interrupt_reason_and_retry.sql
-- Records why an agent run did not finish, and keeps what is needed to run
-- it again.
--
-- interrupt_reason is set by services/agent-runner whenever a turn ends
-- without completing (failed, or paused after a provider error), and cleared
-- by its next status write ("running", "finished", ...), the same way
-- error_message is. NULL means "not interrupted". The values:
--   runner_shutdown      agent-runner was shut down (SIGTERM) mid-turn
--   orphaned             agent-runner died mid-turn; its startup
--                        reconciliation found no live sandbox
--   timeout              the turn hit the agent's timeout
--   max_tool_calls       the turn hit the agent's tool-call cap
--   provider_rate_limit  the LLM provider rate-limited the run
--   provider_credits     the LLM provider account is out of credits/quota
--   sandbox_start_failed the per-conversation sandbox or environment
--                        could not be started
--   bridge_offline       an acp agent's local bridge was not connected
--   error                any other failure
--
-- trigger_topic/trigger_payload are the exact trigger a non-interactive
-- conversation (task_assigned, comment_mention, description_write,
-- automation_message) was dispatched with, so it can be retried later. Before
-- this, an automation_message's text lived only in the trigger itself.
--
-- retry_of_conversation_id links a retry to the conversation it re-runs.
--
-- IF NOT EXISTS throughout so this migration is safe to re-run.

BEGIN;

ALTER TABLE agent_conversations
    ADD COLUMN IF NOT EXISTS interrupt_reason TEXT,
    ADD COLUMN IF NOT EXISTS trigger_topic TEXT,
    ADD COLUMN IF NOT EXISTS trigger_payload JSONB,
    ADD COLUMN IF NOT EXISTS retry_of_conversation_id UUID
        REFERENCES agent_conversations(id) ON DELETE SET NULL;

ALTER TABLE agent_conversations
    DROP CONSTRAINT IF EXISTS agent_conversations_interrupt_reason_check;
ALTER TABLE agent_conversations
    ADD CONSTRAINT agent_conversations_interrupt_reason_check
    CHECK (interrupt_reason IS NULL OR interrupt_reason IN (
        'runner_shutdown', 'orphaned', 'timeout', 'max_tool_calls',
        'provider_rate_limit', 'provider_credits', 'sandbox_start_failed',
        'bridge_offline', 'error'));

-- The "interrupted runs" list filters on interrupt_reason IS NOT NULL within
-- a project; most rows have none, so a partial index stays small.
CREATE INDEX IF NOT EXISTS idx_agent_conversations_interrupted
    ON agent_conversations (project_id, created_at DESC)
    WHERE interrupt_reason IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_agent_conversations_retry_of
    ON agent_conversations (retry_of_conversation_id)
    WHERE retry_of_conversation_id IS NOT NULL;

COMMIT;
