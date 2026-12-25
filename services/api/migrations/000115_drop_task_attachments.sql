-- 000115_drop_task_attachments.sql
-- A task's attachments are the files of its folder (000114), so task_attachments
-- goes. What it still held moves onto the file:
--
--   * files.attachment_id: the id the attachment had in task_attachments, which
--     saved links (attachment://<project>/<task>/<id>) use. NULL for a newer
--     attachment, whose id is the file's own;
--   * a file attached from outside the task's folder (an annotation's
--     screenshot) moves into that folder.
--
-- created_by and created_at go with the table: files has uploaded_by and
-- created_at.

-- Dropping the table also locks the tables it references, and creating a task
-- folder checks its project's and parent's rows. As in 000114, take every lock at
-- once and hold none while waiting. Every request reads accounts, so this is a
-- file of its own: requests wait only for the copy below (3 seconds for 67,000
-- attachments on a laptop), not for the folder merge in 000114.
DO $$
BEGIN
    LOOP
        BEGIN
            LOCK TABLE task_attachments, files, tasks, accounts IN ACCESS EXCLUSIVE MODE NOWAIT;
            LOCK TABLE projects, file_folders IN EXCLUSIVE MODE NOWAIT;
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END;
$$;

ALTER TABLE files ADD COLUMN attachment_id UUID;

-- A file belongs to one task. If it was attached to two, the one whose folder
-- holds it keeps it, or else the newest, a deleted task last.
UPDATE files f
   SET attachment_id = a.id,
       project_id    = a.project_id,
       folder_id     = CASE WHEN a.in_folder THEN f.folder_id ELSE file_ensure_task_folder(a.task_id) END
  FROM (
        SELECT DISTINCT ON (ta.file_id) ta.file_id, ta.id, ta.task_id, t.project_id, d.id IS NOT NULL AS in_folder
          FROM task_attachments ta
          JOIN tasks t ON t.id = ta.task_id
          JOIN files x ON x.id = ta.file_id
          LEFT JOIN file_folders d ON d.id = x.folder_id AND d.task_id = ta.task_id
         ORDER BY ta.file_id, d.id IS NULL, t.deleted_at IS NOT NULL, ta.created_at DESC, ta.id
       ) a
 WHERE f.id = a.file_id;

DROP TABLE task_attachments;
DROP FUNCTION file_on_task_attachment_delete();
