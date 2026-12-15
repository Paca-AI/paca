-- 000109_workspace_unique_agent_handles.sql
-- Agent handles are unique across the whole workspace, not just within one
-- project or among global agents. Previously a project-scoped agent in one
-- project could share a handle with a project-scoped agent in another project
-- or with a global agent; inviting a global agent into a project with a
-- colliding project-scoped handle then failed at invite time. Making the
-- rule workspace-wide removes that ambiguity and lets the write path rely on
-- the DB constraint instead of service-side lookups.

-- Block concurrent agent/account writes so deduplication and the trigger
-- replacement happen atomically for all live accounts. Lock accounts first:
-- insertAgentTx/UpdateAgent write accounts before agents, so the reverse
-- order here could deadlock with an in-flight write during a rolling deploy.
LOCK TABLE accounts IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE agents IN SHARE ROW EXCLUSIVE MODE;

-- Keep the oldest live agent's handle and rename later duplicates
-- deterministically to <handle>-2, <handle>-3, ... (skipping any handle
-- already used by another live agent). Soft-deleted accounts are ignored:
-- their handles remain reusable, matching the live-uniqueness rule.
DO $$
DECLARE
    duplicate RECORD;
    suffix BIGINT;
    candidate TEXT;
BEGIN
    FOR duplicate IN
        SELECT id, handle, created_at
        FROM (
            SELECT g.id, g.handle, a.created_at,
                   row_number() OVER (
                       PARTITION BY g.handle
                       ORDER BY a.created_at, g.id
                   ) AS position
            FROM agents g
            JOIN accounts a ON a.id = g.id
            WHERE a.deleted_at IS NULL
        ) ranked
        WHERE position > 1
        ORDER BY created_at, id
    LOOP
        suffix := 2;
        LOOP
            candidate := duplicate.handle || '-' || suffix::text;
            EXIT WHEN NOT EXISTS (
                SELECT 1
                FROM agents g
                JOIN accounts a ON a.id = g.id
                WHERE a.deleted_at IS NULL
                  AND g.handle = candidate
            );
            suffix := suffix + 1;
        END LOOP;
        UPDATE agents SET handle = candidate WHERE id = duplicate.id;
    END LOOP;
END $$;

-- Workspace-wide uniqueness of live agent handles. Username/email rules are
-- unchanged from 000066_unified_accounts.sql; the handle subquery drops the
-- per-project equality condition.
CREATE OR REPLACE FUNCTION account_identifier_conflict(p_id UUID) RETURNS TEXT
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN a.deleted_at IS NOT NULL THEN NULL ELSE COALESCE(
        (SELECT 'username' FROM users me
           JOIN users o ON o.username = me.username AND o.id <> me.id
           JOIN accounts oa ON oa.id = o.id AND oa.deleted_at IS NULL
          WHERE me.id = p_id LIMIT 1),
        (SELECT 'email' FROM users me
           JOIN users o ON o.email = me.email AND o.id <> me.id
           JOIN accounts oa ON oa.id = o.id AND oa.deleted_at IS NULL
          WHERE me.id = p_id AND me.email IS NOT NULL LIMIT 1),
        (SELECT 'handle' FROM agents me
           JOIN agents o ON o.handle = me.handle AND o.id <> me.id
           JOIN accounts oa ON oa.id = o.id AND oa.deleted_at IS NULL
          WHERE me.id = p_id LIMIT 1)
    ) END
    FROM accounts a WHERE a.id = p_id
$$;

CREATE OR REPLACE FUNCTION enforce_live_unique_identifiers() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    broken TEXT;
BEGIN
    -- Serialise identifier writes (rare) so two concurrent inserts cannot both
    -- pass the check; the lock is released at transaction end.
    PERFORM pg_advisory_xact_lock(hashtextextended('paca.account_identifiers', 0));
    broken := account_identifier_conflict(NEW.id);
    IF broken IS NOT NULL THEN
        RAISE EXCEPTION 'duplicate live account %', broken
            USING ERRCODE = 'unique_violation',
                  CONSTRAINT = CASE broken
                      WHEN 'username' THEN 'uni_users_username_active'
                      WHEN 'email'    THEN 'uni_users_email_active'
                      ELSE 'uq_agents_handle'
                  END;
    END IF;
    RETURN NULL;
END $$;

-- project_id no longer affects handle uniqueness, so only handle changes need
-- to re-check the agent trigger.
DROP TRIGGER IF EXISTS trg_agents_live_unique ON agents;
CREATE TRIGGER trg_agents_live_unique
    AFTER INSERT OR UPDATE OF handle ON agents
    FOR EACH ROW EXECUTE FUNCTION enforce_live_unique_identifiers();

-- Abort if duplicate live handles survived deduplication.
DO $$
DECLARE
    bad INTEGER;
BEGIN
    SELECT count(*) INTO bad
    FROM accounts a
    WHERE a.kind = 'agent'
      AND a.deleted_at IS NULL
      AND account_identifier_conflict(a.id) = 'handle';
    IF bad > 0 THEN
        RAISE EXCEPTION '000109 self-check: % live agent handle duplicate(s)', bad;
    END IF;
END $$;
