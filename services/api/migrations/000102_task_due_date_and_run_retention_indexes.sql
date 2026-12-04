-- Indexes for two paths that had none and get slower as an instance ages.
--
-- 1. Tasks by due date within a project. Serves three queries:
--      * the due-date scheduler (ListDueDateCandidates), which runs every
--        minute and previously read every live task of every project that has
--        an active "due date reached" automation;
--      * the task list sorted by due date (due_date, created_at, id keyset);
--      * due-date range filters (calendar and timeline views).
--    Partial on deleted_at IS NULL like idx_tasks_cursor_pagination, because
--    every one of those queries excludes soft-deleted tasks.
--
-- 2. Automation runs by start time, for the optional run-history retention
--    worker (AUTOMATION_RUN_RETENTION_DAYS), which removes the oldest finished
--    runs in batches.
--
-- Plain CREATE INDEX (not CONCURRENTLY): migrations run inside a transaction.
-- It blocks writes to the table for the duration of the build — about a second
-- per few hundred thousand rows.
CREATE INDEX IF NOT EXISTS idx_tasks_project_due_date
    ON tasks (project_id, due_date, created_at, id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_automation_runs_started_at
    ON automation_runs (started_at);
