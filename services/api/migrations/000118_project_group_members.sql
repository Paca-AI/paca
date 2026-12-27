-- 000118_project_group_members.sql
-- Access through a project group: a person in a group gets its roles in every
-- project of the group.
--
-- Two things make that work, and access needs both:
--   * the role, read live from project_group_members through the view below;
--   * an active project_members row in each project, kept by the API whenever a
--     group's members, a group's projects or an agent's allow-list change
--     (internal/repository/postgres/project_group_sync.go).
-- A missing step in the second one can only take access away.

-- Deleting a group or a role that people hold through a group is refused, so
-- neither delete changes who may see a project.
CREATE TABLE IF NOT EXISTS project_group_members (
    group_id   UUID NOT NULL REFERENCES project_groups(id) ON DELETE RESTRICT,
    account_id UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    role_id    UUID NOT NULL REFERENCES roles(id) ON DELETE RESTRICT,
    created_by UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (group_id, account_id, role_id)
);
CREATE INDEX IF NOT EXISTS idx_project_group_members_account ON project_group_members (account_id);
CREATE INDEX IF NOT EXISTS idx_project_group_members_role ON project_group_members (role_id);

-- Every role that applies: given directly (role_attachments), or through the
-- project's group. An agent gets a group's roles only in the projects its
-- allow-list names. A migration that changes one of the columns used here has to
-- recreate the view.
CREATE OR REPLACE VIEW effective_role_attachments AS
SELECT ra.role_id, ra.account_id, ra.project_id, NULL::uuid AS project_group_id, ra.created_at
FROM role_attachments ra
UNION ALL
SELECT gm.role_id, gm.account_id, p.id, gm.group_id, gm.created_at
FROM project_group_members gm
JOIN projects p ON p.project_group_id = gm.group_id AND p.deleted_at IS NULL
LEFT JOIN agents ag ON ag.id = gm.account_id
WHERE ag.allowed_project_ids IS NULL
   OR ag.allowed_project_ids @> to_jsonb(p.id::text);
