-- 000123_add_agent_hooks.sql
-- Durable lifecycle hook configuration for llm agents. Hooks are shell
-- commands run by agent-runner against structured JSON stdin; see
-- services/agent-runner/internal/hooks for the runtime contract.
--
-- The first slice is agent-scoped only. Project-scoped inheritance is a
-- follow-up and will extend this table or add a sibling owner column.

CREATE TABLE agent_hooks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    event TEXT NOT NULL CHECK (event IN (
        'session.start',
        'turn.start',
        'tool.call.before',
        'tool.call.after',
        'turn.end'
    )),
    matcher TEXT NOT NULL DEFAULT '',
    command TEXT NOT NULL CHECK (btrim(command) <> ''),
    timeout_seconds INTEGER NOT NULL DEFAULT 10
        CHECK (timeout_seconds BETWEEN 1 AND 60),
    blocking BOOLEAN NOT NULL DEFAULT true,
    on_error TEXT NOT NULL DEFAULT 'open'
        CHECK (on_error IN ('open', 'closed')),
    enabled BOOLEAN NOT NULL DEFAULT true,
    position INTEGER NOT NULL DEFAULT 0 CHECK (position >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (event = 'tool.call.before' AND blocking)
        OR (event <> 'tool.call.before' AND NOT blocking)
    )
);

CREATE INDEX idx_agent_hooks_agent_position
    ON agent_hooks (agent_id, position, id);
