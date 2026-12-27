package integration_test

import (
	"database/sql"
	"io/fs"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/migrations"
)

const taskFolderMigrationFile = "000114_task_folder_owner.sql"

// beforeMigration returns a database with every migration before file applied,
// and the SQL of file.
func beforeMigration(t *testing.T, file string) (*sql.DB, string) {
	t.Helper()
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, file)); err != nil {
		t.Fatalf("migrate up to %s: %v", file, err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, file)
	if err != nil {
		t.Fatal(err)
	}
	return db, string(sqlText)
}

// Before 000114 a prefix change left a task with one folder per prefix. The
// migration links each folder to its task and merges the extra ones.
func TestTaskFolderMigration_LinksAndMergesFolders(t *testing.T) {
	db, sqlText := beforeMigration(t, taskFolderMigrationFile)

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
	// A folder below the extra one, with a folder of its own.
	child, grandchild, deep := uuid.New(), uuid.New(), upload(split)
	mustExec(t, db, `INSERT INTO file_folders (id, project_id, parent_id, name) VALUES ($1,$3,$4,'child'), ($2,$3,$1,'grandchild')`, child, grandchild, project, extra)
	mustExec(t, db, `UPDATE files SET folder_id = $1 WHERE id = $2`, grandchild, deep)

	if _, err := db.ExecContext(t.Context(), sqlText); err != nil {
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
	if n := count(`SELECT COUNT(*) FROM files f JOIN file_folders g ON g.id = f.folder_id JOIN file_folders c ON c.id = g.parent_id
		WHERE f.id = $1 AND g.id = $2 AND c.id = $3 AND c.parent_id = $4`, deep, grandchild, child, kept); n != 1 {
		t.Error("the folders below a merged folder must move with their files")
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

// Servers still running the old code write while the migration runs, and they
// lock its tables in different orders: trashing a folder updates file_folders
// before files, restoring one updates files first. Neither side may deadlock,
// and a prefix change that is about to commit must not be missed.
func TestTaskFolderMigration_WaitsForWritesInFlight(t *testing.T) {
	const (
		writeFolder  = `UPDATE file_folders SET updated_at = NOW()`
		writeFile    = `UPDATE files SET updated_at = NOW()`
		writeTask    = `UPDATE tasks SET updated_at = NOW()`
		changePrefix = `UPDATE projects SET task_id_prefix = 'NEW'`
	)
	for name, tc := range map[string]struct{ first, second, folder string }{
		"folder then file": {writeFolder, writeFile, "OLD-1"},
		"file then folder": {writeFile, writeFolder, "OLD-1"},
		"task then file":   {writeTask, writeFile, "OLD-1"},
		// The migration's foreign key check needs a task row that an edit has locked.
		"row lock then task": {`SELECT id FROM tasks FOR UPDATE`, writeTask, "OLD-1"},
		"read then file":     {`SELECT id FROM file_folders`, writeFile, "OLD-1"},
		"prefix change":      {changePrefix, `SELECT 1`, "NEW-1"},
	} {
		t.Run(name, func(t *testing.T) {
			db, sqlText := beforeMigration(t, taskFolderMigrationFile)
			project, task, file := uuid.New(), uuid.New(), uuid.New()
			mustExec(t, db, `INSERT INTO projects (id, name, task_id_prefix) VALUES ($1, 'P', 'OLD')`, project)
			mustExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1, $2, 1, 'task')`, task, project)
			mustExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, upload_status) VALUES ($1, $2, 'b', 'a.txt', 'uploaded')`,
				file, "tasks/"+task.String()+"/"+file.String()+"/a.txt")

			migrateDuring(t, db, sqlText, tc.first, tc.second)
			var got string
			if err := db.QueryRowContext(t.Context(), `SELECT name FROM file_folders WHERE task_id = $1`, task).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.folder {
				t.Errorf("task folder = %s, want %s", got, tc.folder)
			}
		})
	}
}

// migrateDuring runs a migration while a server still on the old code has a
// transaction open: it has run first, and runs second and commits once the
// migration waits for it. Both must succeed.
func migrateDuring(t *testing.T, db *sql.DB, sqlText, first, second string) {
	t.Helper()
	old, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Rollback() }()
	if _, err := old.ExecContext(t.Context(), first); err != nil {
		t.Fatal(err)
	}

	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var pid int
	if err := conn.QueryRowContext(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	migrated := make(chan error, 1)
	go func() {
		_, err := conn.ExecContext(t.Context(), sqlText)
		migrated <- err
	}()
	// Go on once the migration waits, for a lock or between two tries.
	for waiting, deadline := false, time.Now().Add(20*time.Second); !waiting; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the migration never waited for the open transaction")
		}
		if err := db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE pid = $1 AND state = 'active' AND wait_event_type IN ('Lock', 'Timeout'))`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := old.ExecContext(t.Context(), second); err != nil {
		t.Fatalf("the old server's write failed: %v", err)
	}
	if err := old.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-migrated; err != nil {
		t.Fatalf("migration failed: %v", err)
	}
}
