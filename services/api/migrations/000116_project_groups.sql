-- 000116_project_groups.sql
-- Project groups: a workspace-level name that projects can be filed under. A
-- project is in at most one group, and groups are flat. Being in a group gives
-- nobody access to a project.

CREATE TABLE IF NOT EXISTS project_groups (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    created_by UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE projects
    ADD COLUMN IF NOT EXISTS project_group_id UUID REFERENCES project_groups(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_projects_project_group_id
    ON projects (project_group_id) WHERE project_group_id IS NOT NULL;

-- ADMIN gets the statement the shipped role has
-- (bootstrap/defaultroles/policies/admin.json). An ADMIN that already names
-- project groups is left alone, which also makes this safe to run twice.
UPDATE roles
   SET policy = jsonb_set(policy, '{statements}',
           (policy->'statements')
           || '[{"sid": "ProjectGroups", "effect": "Allow",
                 "actions": ["*"],
                 "resources": ["project_group", "project_group/*"]}]'::jsonb),
       updated_at = NOW()
 WHERE project_id IS NULL AND name = 'ADMIN'
   AND jsonb_typeof(policy->'statements') = 'array'
   AND policy::text NOT LIKE '%project_group%';
