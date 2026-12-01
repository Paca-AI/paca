-- 000100_add_agent_assigned_comment_trigger.sql
-- Lets an agent react to comments on the tasks it is assigned to without
-- being @-mentioned (https://github.com/Paca-AI/paca/issues/841):
--
--   * agents.assigned_comment_trigger — off by default. When on, a comment
--     by a person (never an agent or an automation) on a task the agent is
--     assigned to starts a comment_mention conversation for it, unless the
--     comment already @-mentions the agent (which triggers on its own).
--
--   * agents.assigned_comment_window_minutes — how long to collect further
--     comments on the same task before starting that conversation, so a
--     burst of comments becomes one turn carrying all of them instead of
--     one conversation per comment. 0 starts the conversation immediately.
--
--   * agent_pending_comment_triggers — the comments collected during that
--     window, one row per (agent, task). The first comment fixes fire_at;
--     later comments on the same task append their text and bump the
--     count. worker.AssignedCommentConsumer fills and fires the rows.
--
-- IF NOT EXISTS throughout so this migration is safe to re-run.

BEGIN;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS assigned_comment_trigger BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS assigned_comment_window_minutes INTEGER NOT NULL DEFAULT 2;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'ck_agents_assigned_comment_window_range'
    ) THEN
        ALTER TABLE agents ADD CONSTRAINT ck_agents_assigned_comment_window_range
            CHECK (assigned_comment_window_minutes >= 0 AND assigned_comment_window_minutes <= 1440);
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS agent_pending_comment_triggers (
    agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    task_id uuid NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    -- The member whose comment is used to authorize the trigger: the last
    -- person who commented during the window.
    actor_member_id uuid NOT NULL REFERENCES project_members(id) ON DELETE CASCADE,
    first_comment_id uuid NOT NULL,
    last_comment_id uuid NOT NULL,
    comment_count integer NOT NULL DEFAULT 1,
    -- Plain text of every collected comment, in order, separated by blank
    -- lines: the message the conversation starts with.
    message text NOT NULL,
    fire_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, task_id)
);

-- Backs "give me every row whose window has elapsed".
CREATE INDEX IF NOT EXISTS idx_agent_pending_comment_triggers_fire_at
    ON agent_pending_comment_triggers(fire_at);

COMMIT;
