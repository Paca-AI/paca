package integration_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/migrations"
)

const taskFolderMigrationFile = "000114_task_folder_owner.sql"

// Before 000114 a prefix change left a task with one folder per prefix. The
// migration links each folder to its task and merges the extra ones.
func TestTaskFolderMigration_LinksAndMergesFolders(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, taskFolderMigrationFile)); err != nil {
		t.Fatalf("migrate to 000113: %v", err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, taskFolderMigrationFile)
	if err != nil {
		t.Fatal(err)
	}

	project, user := uuid.New(), uuid.New()
	mustExec(t, db, `INSERT INTO accounts (id, kind, name) VALUES ($1, 'service_account', 'S')`, user)
	mustExec(t, db, `INSERT INTO projects (id, name, task_id_prefix) VALUES ($1, 'P', 'OLD')`, project)
	split, stale, plain := uuid.New(), uuid.New(), uuid.New()
	mustExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$4,1,'split'), ($2,$4,2,'stale'), ($3,$4,3,'plain')`, split, stale, plain, project)
	// Another project whose task has the same number must not be mixed in.
	neighbour, theirs := uuid.New(), uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name, task_id_prefix) VALUES ($1, 'N', 'NEXT')`, neighbour)
	mustExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'theirs')`, theirs, neighbour)
	upload := func(task uuid.UUID) uuid.UUID {
		id := uuid.New()
		mustExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, upload_status) VALUES ($1, $2, 'b', 'a.txt', 'uploaded')`,
			id, "tasks/"+task.String()+"/"+id.String()+"/a.txt")
		return id
	}
	folderNamed := func(name string) uuid.UUID {
		var id uuid.UUID
		if err := db.QueryRowContext(t.Context(), `SELECT id FROM file_folders WHERE project_id = $1 AND system_key = 'task' AND name = $2`, project, name).Scan(&id); err != nil {
			t.Fatalf("folder %s: %v", name, err)
		}
		return id
	}

	early, staleFile := upload(split), upload(stale)
	mustExec(t, db, `UPDATE projects SET task_id_prefix = 'NEW' WHERE id = $1`, project)
	late := upload(split)
	upload(plain)
	theirFile := upload(theirs)
	extra, kept := folderNamed("OLD-1"), folderNamed("NEW-1")
	mustExec(t, db, `INSERT INTO file_stars (user_id, item_id) VALUES ($1, $2), ($1, $3)`, user, extra, kept)
	mustExec(t, db, `INSERT INTO file_recents (user_id, item_id) VALUES ($1, $2)`, user, extra)

	if _, err := db.ExecContext(t.Context(), string(sqlText)); err != nil {
		t.Fatalf("apply %s: %v", taskFolderMigrationFile, err)
	}

	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT COUNT(*) FROM file_folders WHERE project_id = $1 AND system_key = 'task'`, project); n != 3 {
		t.Errorf("task folders = %d, want one per task", n)
	}
	for task, name := range map[uuid.UUID]string{split: "NEW-1", stale: "NEW-2", plain: "NEW-3"} {
		if n := count(`SELECT COUNT(*) FROM file_folders WHERE task_id = $1 AND name = $2`, task, name); n != 1 {
			t.Errorf("task %s has %d folders named %s, want 1", task, n, name)
		}
	}
	if n := count(`SELECT COUNT(*) FROM files f JOIN file_folders d ON d.id = f.folder_id
		WHERE f.id = $1 AND d.project_id = $2 AND d.task_id = $3 AND d.name = 'NEXT-1'`, theirFile, neighbour, theirs); n != 1 {
		t.Error("another project's folder with the same task number must stay as it was")
	}
	for _, f := range []uuid.UUID{early, late} {
		if n := count(`SELECT COUNT(*) FROM files WHERE id = $1 AND folder_id = $2 AND deleted_at IS NULL`, f, kept); n != 1 {
			t.Errorf("file %s is not in the merged folder", f)
		}
	}
	if n := count(`SELECT COUNT(*) FROM files f JOIN file_folders d ON d.id = f.folder_id WHERE f.id = $1 AND d.task_id = $2`, staleFile, stale); n != 1 {
		t.Error("a folder with only an old name must keep its file")
	}
	if n := count(`SELECT COUNT(*) FROM file_stars`) + count(`SELECT COUNT(*) FROM file_recents`); n != 1 {
		t.Errorf("stars and recents = %d, want only the star of the kept folder", n)
	}

	// The next upload finds the linked folder, and deleting the project still works.
	next := upload(split)
	if n := count(`SELECT COUNT(*) FROM files WHERE id = $1 AND folder_id = $2`, next, kept); n != 1 {
		t.Error("a new upload must land in the task's folder")
	}
	mustExec(t, db, `DELETE FROM projects WHERE id = $1`, project)
	if n := count(`SELECT COUNT(*) FROM file_folders WHERE project_id = $1`, project); n != 0 {
		t.Errorf("%d folders left after deleting the project", n)
	}
}
