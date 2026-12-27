-- 000114_add_agent_trigger_toggles.sql
-- Per-agent switches for the trigger types that may start a conversation for
-- an agent (https://github.com/Paca-AI/paca/issues/1138):
--
--   * trigger_task_assigned       — TriggerTaskAssigned (a task is assigned to
--                                   the agent, or an automation fires
--                                   trigger_ai_agent on a task)
--   * trigger_comment_mention     — TriggerCommentMention /
--                                   TriggerDocCommentMention (an @-mention in a
--                                   task or document comment, and the
--                                   assigned-comment batches that end in the
--                                   same conversation)
--   * trigger_description_write   — TriggerDescriptionWrite ("write with AI")
--   * trigger_automation_message  — TriggerDirectMessage (an automation or Git
--                                   event messaging the agent with no task)
--   * trigger_chat_message        — StartChatSession / SendChatMessage and
--                                   their global-chat siblings
--
-- All five default to true, so every existing agent keeps today's behavior. A
-- type that is switched off makes its trigger a no-op: no agent_conversations
-- row, no dispatch, and no error.
--
-- IF NOT EXISTS throughout so this migration is safe to re-run.

BEGIN;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS trigger_task_assigned BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS trigger_comment_mention BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS trigger_description_write BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS trigger_automation_message BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS trigger_chat_message BOOLEAN NOT NULL DEFAULT true;

COMMIT;
