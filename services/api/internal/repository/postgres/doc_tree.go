package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
)

// docFolderNodesSQL is every documentation folder, trashed ones included.
// Authorization walks folder ancestors over this rather than the doc_folders
// view, which hides trashed folders: a document in a trashed folder would
// otherwise lose the folder conditions that apply to it.
const docFolderNodesSQL = `(SELECT id, parent_id, project_id FROM file_folders WHERE area = 'docs' AND system_key IS NULL)`

// DocFolderAncestors returns the documentation folder and its parents, nearest
// first; empty when folderID is not a documentation folder of the project.
func (r *FileRepository) DocFolderAncestors(ctx context.Context, projectID, folderID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	// The path array ends a corrupt parent cycle.
	if err := r.db.SelectContext(ctx, &ids, `
		WITH RECURSIVE anc(id, parent_id, path) AS (
			SELECT f.id, f.parent_id, ARRAY[f.id] FROM `+docFolderNodesSQL+` f WHERE f.id = $1 AND f.project_id = $2
			UNION ALL
			SELECT f.id, f.parent_id, a.path || f.id FROM `+docFolderNodesSQL+` f JOIN anc a ON f.id = a.parent_id
			WHERE f.project_id = $2 AND f.id <> ALL(a.path)
		) SELECT id FROM anc ORDER BY cardinality(path)`, folderID, projectID); err != nil {
		return nil, fmt.Errorf("file repo: doc folder ancestors: %w", err)
	}
	return ids, nil
}

// DocTree returns what an operation on the node reaches: a documentation folder
// with its contents, or a document. It is nil when id is neither in the project
// (the handler answers for that).
func (r *FileRepository) DocTree(ctx context.Context, projectID, id uuid.UUID) (*docdom.Tree, error) {
	var folders []struct {
		ID       uuid.UUID  `db:"id"`
		ParentID *uuid.UUID `db:"parent_id"`
	}
	if err := r.db.SelectContext(ctx, &folders, `
		WITH RECURSIVE sub(id, parent_id, path) AS (
			SELECT f.id, f.parent_id, ARRAY[f.id] FROM `+docFolderNodesSQL+` f WHERE f.id = $1 AND f.project_id = $2
			UNION ALL
			SELECT f.id, f.parent_id, s.path || f.id FROM `+docFolderNodesSQL+` f JOIN sub s ON f.parent_id = s.id
			WHERE f.project_id = $2 AND f.id <> ALL(s.path)
		) SELECT id, parent_id FROM sub ORDER BY cardinality(path)`, id, projectID); err != nil {
		return nil, fmt.Errorf("file repo: doc tree folders: %w", err)
	}

	tree := &docdom.Tree{}
	// A document that was purged, or deleted outside the trash, is gone.
	const liveOrTrashed = `view_id IS NULL AND (deleted_at IS NULL OR trashed_at IS NOT NULL)`
	docsQuery := `SELECT id, folder_id, deleted_at IS NOT NULL AS trashed, source_locked, locked_by
		FROM documents WHERE project_id = $1 AND ` + liveOrTrashed
	var parent *uuid.UUID
	var args []any
	if len(folders) > 0 {
		ids := make([]uuid.UUID, len(folders))
		for i, f := range folders {
			ids[i] = f.ID
			tree.Folders = append(tree.Folders, docdom.TreeFolder{ID: f.ID, ParentID: f.ParentID})
		}
		parent = folders[0].ParentID
		docsQuery += ` AND folder_id = ANY($2::uuid[])`
		args = []any{projectID, uuidStrings(ids)}
	} else {
		docsQuery += ` AND id = $2`
		args = []any{projectID, id}
	}

	var docs []struct {
		ID           uuid.UUID  `db:"id"`
		FolderID     *uuid.UUID `db:"folder_id"`
		Trashed      bool       `db:"trashed"`
		SourceLocked bool       `db:"source_locked"`
		LockedBy     *uuid.UUID `db:"locked_by"`
	}
	if err := r.db.SelectContext(ctx, &docs, docsQuery, args...); err != nil {
		return nil, fmt.Errorf("file repo: doc tree documents: %w", err)
	}
	for _, d := range docs {
		tree.Docs = append(tree.Docs, docdom.TreeDocument{ID: d.ID, FolderID: d.FolderID, Trashed: d.Trashed, SourceLocked: d.SourceLocked, LockedBy: d.LockedBy})
	}
	if len(folders) == 0 {
		if len(docs) == 0 {
			return nil, nil
		}
		parent = docs[0].FolderID
	}
	if parent == nil {
		return tree, nil
	}

	above, err := r.DocFolderAncestors(ctx, projectID, *parent)
	if err != nil {
		return nil, err
	}
	tree.Above = above
	if len(above) > 0 {
		err := r.db.GetContext(ctx, &tree.ParentTrashed, `SELECT deleted_at IS NOT NULL FROM file_folders WHERE id = $1`, above[0])
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("file repo: doc tree parent: %w", err)
		}
	}
	return tree, nil
}
