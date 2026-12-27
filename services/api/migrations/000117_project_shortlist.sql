-- 000117_project_shortlist.sql
-- One person's own shortcuts to projects: the ones they starred and
-- when they last opened one. Never read for authorization.
CREATE TABLE IF NOT EXISTS project_shortlist (
    account_id     UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    project_id     UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    starred_at     TIMESTAMPTZ,
    last_opened_at TIMESTAMPTZ,
    PRIMARY KEY (account_id, project_id)
);
