-- 000114_task_folder_owner.sql
-- A task's folder ("Task attachments/<KEY-n>") belongs to the task by id.
--
-- Until now only its name tied it to the task, so changing the project's task
-- ID prefix left the old folder behind and the next upload started a second
-- one. The attachments of a task are now read from its folder
-- (docs/product/file-management.md), so there must be exactly one:
--
--   * file_folders.task_id names the task;
--   * folders a prefix change had split are merged;
--   * a prefix change renames the project's task folders.
--
-- task_attachments stays: its ids are in links people have saved, and it ties
-- an annotation's screenshot, which has its own default folder, to a task.

-- Servers still running the old code write while this runs: an upload could add
-- an unlinked folder, or a prefix change be missed, after the backfill has
-- passed. They lock these tables in different orders (trashing a folder updates
-- file_folders before files, restoring one updates files first), so take every
-- lock this file needs at once and hold none while waiting: no order is safe.
DO $$
BEGIN
    LOOP
        BEGIN
            LOCK TABLE file_folders IN ACCESS EXCLUSIVE MODE NOWAIT;
            -- Also waits for SELECT ... FOR UPDATE: linking a folder checks its task's row.
            LOCK TABLE tasks IN EXCLUSIVE MODE NOWAIT;
            LOCK TABLE projects, files IN SHARE ROW EXCLUSIVE MODE NOWAIT;
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END;
$$;

ALTER TABLE file_folders
    ADD COLUMN IF NOT EXISTS task_id UUID REFERENCES tasks(id) ON DELETE SET NULL;

CREATE OR REPLACE FUNCTION file_task_folder_name(p_prefix TEXT, p_number BIGINT) RETURNS TEXT AS $$
    SELECT COALESCE(NULLIF(p_prefix, ''), 'TASK') || '-' || p_number::text;
$$ LANGUAGE sql IMMUTABLE;

-- -------------------------------------------------------------------------
-- Backfill
-- -------------------------------------------------------------------------

-- Every task folder is named <prefix>-<number>, and a number is never reused
-- in a project, so the number alone finds the task whatever the prefix was.
-- Keep the folder with the current name, or else the newest, and move what the
-- others hold into it.
CREATE TEMP TABLE task_folder_merge ON COMMIT DROP AS
SELECT d.id, t.id AS task_id, file_task_folder_name(p.task_id_prefix, t.task_number) AS name,
       first_value(d.id) OVER (
           PARTITION BY t.id
           ORDER BY (d.name = file_task_folder_name(p.task_id_prefix, t.task_number)) DESC, d.created_at DESC, d.id
       ) AS keep_id
  FROM file_folders d
  JOIN projects p ON p.id = d.project_id
  JOIN tasks t ON t.project_id = d.project_id AND t.task_number::text = substring(d.name FROM '-(\d+)$')
 WHERE d.system_key = 'task';

UPDATE files f SET folder_id = m.keep_id
  FROM task_folder_merge m
 WHERE f.folder_id = m.id AND m.id <> m.keep_id;
UPDATE file_folders c SET parent_id = m.keep_id
  FROM task_folder_merge m
 WHERE c.parent_id = m.id AND m.id <> m.keep_id;
DELETE FROM file_stars   WHERE item_id IN (SELECT id FROM task_folder_merge WHERE id <> keep_id);
DELETE FROM file_recents WHERE item_id IN (SELECT id FROM task_folder_merge WHERE id <> keep_id);
DELETE FROM file_folders WHERE id      IN (SELECT id FROM task_folder_merge WHERE id <> keep_id);
UPDATE file_folders d SET task_id = m.task_id, name = m.name
  FROM task_folder_merge m
 WHERE d.id = m.id;

CREATE UNIQUE INDEX IF NOT EXISTS ux_file_folders_task_id ON file_folders (task_id) WHERE task_id IS NOT NULL;

-- -------------------------------------------------------------------------
-- Find or create the folder by task
-- -------------------------------------------------------------------------

DROP FUNCTION IF EXISTS file_ensure_task_folder(UUID, BIGINT, TEXT);

CREATE OR REPLACE FUNCTION file_ensure_task_folder(p_task UUID) RETURNS UUID AS $$
DECLARE
    v_id UUID;
BEGIN
    SELECT id INTO v_id FROM file_folders WHERE task_id = p_task;
    IF v_id IS NOT NULL THEN
        RETURN v_id;
    END IF;
    INSERT INTO file_folders (project_id, parent_id, name, system_key, task_id)
    SELECT t.project_id, file_ensure_system_folder(t.project_id, 'task_attachments', 'Task attachments'),
           file_task_folder_name(p.task_id_prefix, t.task_number), 'task', t.id
      FROM tasks t JOIN projects p ON p.id = t.project_id
     WHERE t.id = p_task
    ON CONFLICT DO NOTHING
    RETURNING id INTO v_id;
    IF v_id IS NULL THEN
        SELECT id INTO v_id FROM file_folders WHERE task_id = p_task;
    END IF;
    RETURN v_id;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION file_classify(p_key TEXT)
RETURNS TABLE (out_source TEXT, out_project UUID, out_folder UUID) AS $$
DECLARE
    v_uuid_re CONSTANT TEXT := '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
    v_seg     TEXT := split_part(p_key, '/', 2);
    v_project UUID;
BEGIN
    out_project := NULL;
    out_folder  := NULL;
    IF p_key LIKE 'files/%' THEN
        out_source := 'upload';
    ELSIF p_key LIKE 'tasks/%' THEN
        out_source := 'task_attachment';
        IF v_seg ~ v_uuid_re THEN
            SELECT t.project_id INTO v_project FROM tasks t WHERE t.id = v_seg::uuid;
            IF FOUND THEN
                out_project := v_project;
                out_folder  := file_ensure_task_folder(v_seg::uuid);
            END IF;
        END IF;
    ELSIF p_key LIKE 'docs/%' THEN
        out_source := 'doc';
        IF v_seg ~ v_uuid_re THEN
            SELECT d.project_id INTO v_project FROM documents d WHERE d.id = v_seg::uuid;
            IF FOUND THEN
                out_project := v_project;
                out_folder  := file_ensure_system_folder(v_project, 'docs', 'Document files');
            END IF;
        END IF;
    ELSIF p_key LIKE 'annotations/%' THEN
        out_source := 'annotation';
    ELSE
        out_source := 'other';
    END IF;
    RETURN NEXT;
END;
$$ LANGUAGE plpgsql;

-- -------------------------------------------------------------------------
-- The folder's name follows the project's prefix
-- -------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION file_on_project_prefix_change() RETURNS trigger AS $$
BEGIN
    UPDATE file_folders d SET name = file_task_folder_name(NEW.task_id_prefix, t.task_number)
      FROM tasks t
     WHERE t.project_id = NEW.id AND d.task_id = t.id;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER trg_file_project_prefix
    AFTER UPDATE OF task_id_prefix ON projects
    FOR EACH ROW WHEN (OLD.task_id_prefix IS DISTINCT FROM NEW.task_id_prefix)
    EXECUTE FUNCTION file_on_project_prefix_change();
