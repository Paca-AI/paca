-- 000108_add_initiatives.sql
-- Initiatives: workspace-level outcomes that work in several projects
-- contributes to (docs/architecture/initiatives.md).

CREATE TABLE IF NOT EXISTS initiatives (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title             TEXT        NOT NULL,
    description       JSONB,
    status            TEXT        NOT NULL DEFAULT 'proposed'
                      CHECK (status IN ('proposed','active','paused','completed','canceled')),
    importance        INTEGER     NOT NULL DEFAULT 0,
    owner_id          UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    start_date        DATE,
    target_date       DATE,
    metric_name       TEXT,
    metric_unit       TEXT,
    metric_baseline   NUMERIC,
    metric_target     NUMERIC,
    metric_current    NUMERIC,
    metric_updated_at TIMESTAMPTZ,
    created_by        UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ,
    CHECK (start_date IS NULL OR target_date IS NULL OR start_date <= target_date)
);
CREATE INDEX IF NOT EXISTS idx_initiatives_keyset ON initiatives (created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS initiative_projects (
    initiative_id UUID NOT NULL REFERENCES initiatives(id) ON DELETE CASCADE,
    project_id    UUID NOT NULL REFERENCES projects(id)    ON DELETE CASCADE,
    created_by    UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (initiative_id, project_id)
);
CREATE INDEX IF NOT EXISTS idx_initiative_projects_project ON initiative_projects (project_id);

CREATE TABLE IF NOT EXISTS initiative_tasks (
    initiative_id UUID NOT NULL REFERENCES initiatives(id) ON DELETE CASCADE,
    task_id       UUID NOT NULL REFERENCES tasks(id)       ON DELETE CASCADE,
    created_by    UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (initiative_id, task_id)
);
CREATE INDEX IF NOT EXISTS idx_initiative_tasks_task ON initiative_tasks (task_id);

-- The built-in ADMIN role manages initiatives
-- (bootstrap/defaultroles/policies/admin.json). USER gets nothing: an
-- initiative's title and description are visible to every reader, so access
-- is granted on purpose.
UPDATE roles
   SET policy = jsonb_set(policy, '{statements}',
        COALESCE(policy->'statements', '[]'::jsonb) || jsonb_build_array(jsonb_build_object(
            'sid', 'Initiatives',
            'effect', 'Allow',
            'actions', jsonb_build_array('initiatives:read', 'initiatives:write'),
            'resources', jsonb_build_array('initiative/*')))),
       updated_at = NOW()
 WHERE project_id IS NULL
   AND name = 'ADMIN'
   AND policy::text NOT LIKE '%initiatives:%';
