-- 000103_add_agent_allowed_projects.sql
-- Per-agent project allowlist for global agents
-- (https://github.com/orgs/Paca-AI/discussions/847).
--
-- agents.allowed_project_ids is a JSON array of project ids:
--   NULL -> unrestricted (every existing agent, so behaviour is unchanged)
--   []   -> allowed in no project
--   [..] -> allowed only in the listed projects
-- It has no meaning for project-scoped agents. Ids of deleted projects may
-- linger; they match nothing.

ALTER TABLE agents ADD COLUMN IF NOT EXISTS allowed_project_ids JSONB;
