-- 000120_add_project_imports.sql
-- Imports from other tools, Jira Cloud first. An import always creates a new
-- project and fills it in batches from a worker; project_import_items maps
-- each thing read from the source to what was written for it, so a batch can
-- be run again after a crash without writing anything twice.
--
-- Like every migration here this is one-way.

CREATE TABLE IF NOT EXISTS project_imports (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    requested_by  UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    source        TEXT        NOT NULL CHECK (source IN ('jira')),
    -- The source's address and the project read from it, e.g.
    -- acme.atlassian.net and OPS.
    source_site   TEXT        NOT NULL,
    source_key    TEXT        NOT NULL,
    status        TEXT        NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'processing', 'completed', 'failed')),
    phase         TEXT        NOT NULL DEFAULT 'schema',
    -- The source credentials, encrypted with the instance's encryption key.
    -- Kept while the import can still run or be retried, cleared once it
    -- completes.
    credentials   TEXT,
    options       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    progress      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    report        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    error_message TEXT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_project_imports_project
    ON project_imports (project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_project_imports_active
    ON project_imports (updated_at) WHERE status IN ('pending', 'processing');

CREATE TABLE IF NOT EXISTS project_import_items (
    import_id  UUID    NOT NULL REFERENCES project_imports(id) ON DELETE CASCADE,
    -- What the row maps: issue, sprint, status, type, person or field.
    kind       TEXT    NOT NULL,
    source_id  TEXT    NOT NULL,
    -- What it was written as. NULL when nothing was, such as a person with
    -- no matching user.
    target_id  UUID,
    source_key TEXT,
    -- Processing order: an issue's number.
    position   BIGINT  NOT NULL DEFAULT 0,
    done       BOOLEAN NOT NULL DEFAULT FALSE,
    -- What a later phase needs, such as an issue's parent and links.
    data       JSONB,
    PRIMARY KEY (import_id, kind, source_id)
);

CREATE INDEX IF NOT EXISTS idx_project_import_items_pending
    ON project_import_items (import_id, kind, position) WHERE NOT done;

-- projects:import is new. Roles that list projects:create by name get it, so
-- whoever could create a project before can import one; "*" and
-- "projects:*" already cover it. Statements about project groups only are left
-- as they are: an import creates its project outside any group.
UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', (
        SELECT jsonb_agg(
            CASE WHEN jsonb_typeof(s->'actions') = 'array'
                      AND (s->'actions') ? 'projects:create'
                      AND NOT (s->'actions') ? 'projects:import'
                      AND NOT (jsonb_typeof(s->'resources') = 'array'
                               AND s->'resources' <> '[]'::jsonb
                               AND NOT EXISTS (
                                    SELECT 1 FROM jsonb_array_elements_text(
                                        CASE WHEN jsonb_typeof(s->'resources') = 'array'
                                             THEN s->'resources' ELSE '[]'::jsonb END) AS res
                                     WHERE res <> 'project_group' AND NOT starts_with(res, 'project_group/'))) THEN
                jsonb_set(s, '{actions}', (s->'actions') || '["projects:import"]'::jsonb)
            ELSE s END ORDER BY ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS t(s, ord)))
 WHERE jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS s
         WHERE jsonb_typeof(s->'actions') = 'array' AND (s->'actions') ? 'projects:create');
