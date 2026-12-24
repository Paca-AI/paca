-- 000115_drop_task_attachments.sql
-- A task's attachments are the files of its folder (000114), so task_attachments
-- goes. What it still held moves onto the file:
--
--   * files.attachment_id: the id the attachment had in task_attachments, which
--     saved links (attachment://<project>/<task>/<id>) use. NULL for a newer
--     attachment, whose id is the file's own;
--   * files.task_id: the task of a file that lives outside the task's folder.
--     That is an annotation's screenshot, which has its own default folder.
--
-- created_by and created_at go with the table: files has uploaded_by and
-- created_at.

-- Dropping the table also locks the tables it references. As in 000114, take
-- every lock at once and hold none while waiting. Every request reads accounts, so
-- this is a file of its own: requests wait only for the copy below (3 seconds for
-- 67,000 attachments on a laptop), not for the folder merge in 000114.
DO $$
BEGIN
    LOOP
        BEGIN
            LOCK TABLE task_attachments, files, tasks, accounts IN ACCESS EXCLUSIVE MODE NOWAIT;
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END;
$$;

ALTER TABLE files
    ADD COLUMN attachment_id UUID,
    ADD COLUMN task_id       UUID REFERENCES tasks(id) ON DELETE SET NULL;

-- A file belongs to one task. If it was attached to two, the one whose folder
-- holds it keeps it, or else the newest (see LinkFileToTask).
UPDATE files f
   SET attachment_id = a.id, task_id = a.outside_task
  FROM (
        SELECT DISTINCT ON (ta.file_id) ta.file_id, ta.id,
               CASE WHEN d.id IS NULL THEN ta.task_id END AS outside_task
          FROM task_attachments ta
          JOIN files x ON x.id = ta.file_id
          LEFT JOIN file_folders d ON d.id = x.folder_id AND d.task_id = ta.task_id
         ORDER BY ta.file_id, d.id IS NULL, ta.created_at DESC, ta.id
       ) a
 WHERE f.id = a.file_id;

CREATE INDEX idx_files_task ON files (task_id) WHERE task_id IS NOT NULL;

DROP TABLE task_attachments;
DROP FUNCTION file_on_task_attachment_delete();
