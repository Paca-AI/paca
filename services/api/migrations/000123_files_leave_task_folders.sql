-- 000123_files_leave_task_folders.sql
-- The files of a task can now be moved out of its folder
-- (docs/product/file-management.md), to places that only knew files uploaded
-- there.

-- -------------------------------------------------------------------------
-- The project's root
--
-- file_items hid a file with no folder unless it came from the file manager
-- itself, so a task's file moved to the root would have disappeared. A file of
-- a project is listed wherever it is; the rows left out are those the file
-- manager never placed (avatars, an attachment whose task was already gone),
-- which have no project. Only that condition changed since 000096.
-- -------------------------------------------------------------------------

CREATE OR REPLACE VIEW file_items AS
    SELECT d.id, 'folder'::text AS kind, d.project_id, d.parent_id, d.name,
           COALESCE(d.system_key, '') AS system_key, ''::text AS source,
           ''::text AS content_type, 0::bigint AS size, ''::text AS storage_key, ''::text AS bucket,
           d.created_by AS owner_id, d.created_at, d.updated_at, d.deleted_at, d.deleted_by,
           COALESCE(d.area, '') AS area
      FROM file_folders d
    UNION ALL
    SELECT f.id, 'file'::text, f.project_id, f.folder_id, f.file_name,
           ''::text, f.source,
           f.content_type, f.file_size, f.storage_key, f.bucket,
           f.uploaded_by, f.created_at, f.updated_at, f.deleted_at, f.deleted_by,
           COALESCE(ff.area, '')
      FROM files f
      LEFT JOIN file_folders ff ON ff.id = f.folder_id
     WHERE f.upload_status = 'uploaded' AND (f.source = 'upload' OR f.folder_id IS NOT NULL OR f.project_id IS NOT NULL)
    UNION ALL
    SELECT dc.id, 'doc'::text, dc.project_id,
           COALESCE(dc.folder_id, (SELECT r.id FROM file_folders r
                                    WHERE r.project_id = dc.project_id AND r.system_key = 'documentation')),
           dc.title || '.md',
           ''::text, ''::text,
           'text/markdown'::text, 0::bigint, ''::text, ''::text,
           (SELECT pm.account_id FROM project_members pm WHERE pm.id = dc.created_by),
           dc.created_at, dc.updated_at, dc.trashed_at, NULL::uuid,
           'docs'::text
      FROM documents dc
     WHERE dc.view_id IS NULL AND (dc.deleted_at IS NULL OR dc.trashed_at IS NOT NULL);

-- -------------------------------------------------------------------------
-- Documentation
--
-- Deleting a folder in the docs API trashes the files in it, and the trash is
-- emptied. A page comment still uses its screenshot, so that one goes back to
-- the project's screenshots, as FileRepository.Trash does. Otherwise as in
-- 000096, but UNION, so that folders inside each other cannot keep it busy.
-- -------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION doc_folders_view_delete() RETURNS trigger AS $$
DECLARE
    v_ts TIMESTAMPTZ := now();
BEGIN
    WITH RECURSIVE sub AS (
        SELECT id FROM file_folders WHERE id = OLD.id AND deleted_at IS NULL
        UNION
        SELECT c.id FROM file_folders c JOIN sub s ON c.parent_id = s.id WHERE c.deleted_at IS NULL
    )
    UPDATE file_folders SET deleted_at = v_ts, updated_at = v_ts WHERE id IN (SELECT id FROM sub);

    UPDATE documents SET deleted_at = v_ts, trashed_at = v_ts
     WHERE deleted_at IS NULL AND folder_id IN (SELECT id FROM file_folders WHERE deleted_at = v_ts);
    UPDATE files
       SET updated_at = v_ts,
           deleted_at = CASE WHEN source <> 'annotation' THEN v_ts END,
           folder_id  = CASE WHEN source <> 'annotation' THEN folder_id
                             ELSE file_ensure_system_folder(project_id, 'annotations', 'Annotation screenshots') END
     WHERE deleted_at IS NULL AND folder_id IN (SELECT id FROM file_folders WHERE deleted_at = v_ts);
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;
