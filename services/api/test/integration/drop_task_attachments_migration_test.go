package integration_test

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
)

const dropTaskAttachmentsMigrationFile = "000115_drop_task_attachments.sql"

// attachmentFixture is a project with two tasks and files attached to them the
// way the code before 000115 did it: with a task_attachments row.
type attachmentFixture struct {
	db           *sql.DB
	task, second uuid.UUID
}

func newAttachmentFixture(t *testing.T, db *sql.DB) attachmentFixture {
	t.Helper()
	fx := attachmentFixture{db: db, task: uuid.New(), second: uuid.New()}
	project := uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name, task_id_prefix) VALUES ($1, 'P', 'PACA')`, project)
	mustExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$3,1,'a'), ($2,$3,2,'b')`, fx.task, fx.second, project)
	return fx
}

func (fx attachmentFixture) file(t *testing.T, keyPrefix string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, fx.db, `INSERT INTO files (id, storage_key, bucket, file_name, upload_status) VALUES ($1, $2, 'b', 'a.png', 'uploaded')`,
		id, keyPrefix+"/"+id.String()+"/a.png")
	return id
}

func (fx attachmentFixture) attach(t *testing.T, task, file uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, fx.db, `INSERT INTO task_attachments (id, task_id, file_id) VALUES ($1, $2, $3)`, id, task, file)
	return id
}

// The id that saved links use moves onto the file, and a file attached from
// outside the task's folder moves into it.
func TestDropTaskAttachmentsMigration_MovesIDsAndFiles(t *testing.T) {
	db, sqlText := beforeMigration(t, dropTaskAttachmentsMigrationFile)
	fx := newAttachmentFixture(t, db)
	inFolder := "tasks/" + fx.task.String()

	attached, trashed, unattached := fx.file(t, inFolder), fx.file(t, inFolder), fx.file(t, inFolder)
	attachedID, trashedID := fx.attach(t, fx.task, attached), fx.attach(t, fx.task, trashed)
	mustExec(t, db, `UPDATE files SET deleted_at = NOW() WHERE id = $1`, trashed)
	shot := fx.file(t, "annotations")
	shotID := fx.attach(t, fx.task, shot)
	loose := fx.file(t, "annotations")
	// One file on two tasks: the newest gets it, unless the file is in the
	// folder of the other.
	shared := fx.file(t, "annotations")
	fx.attach(t, fx.task, shared)
	sharedID := fx.attach(t, fx.second, shared)
	owned := fx.file(t, inFolder)
	ownedID := fx.attach(t, fx.task, owned)
	fx.attach(t, fx.second, owned)
	// A deleted task does not take the file from a live one.
	deleted, contested := uuid.New(), fx.file(t, "annotations")
	mustExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title, deleted_at) SELECT $1, project_id, 3, 'c', NOW() FROM tasks WHERE id = $2`, deleted, fx.task)
	contestedID := fx.attach(t, fx.task, contested)
	fx.attach(t, deleted, contested)

	if _, err := db.ExecContext(t.Context(), sqlText); err != nil {
		t.Fatalf("apply %s: %v", dropTaskAttachmentsMigrationFile, err)
	}

	none := uuid.Nil
	for name, want := range map[string]struct{ file, attachmentID, task uuid.UUID }{
		"in the task's folder":             {attached, attachedID, fx.task},
		"in the trash":                     {trashed, trashedID, fx.task},
		"never attached":                   {unattached, none, fx.task},
		"screenshot":                       {shot, shotID, fx.task},
		"screenshot of two tasks":          {shared, sharedID, fx.second},
		"in the folder, two tasks":         {owned, ownedID, fx.task},
		"screenshot of no task":            {loose, none, none},
		"screenshot of a deleted task too": {contested, contestedID, fx.task},
	} {
		var id, task uuid.NullUUID
		var sameProject bool
		if err := db.QueryRowContext(t.Context(), `
			SELECT f.attachment_id, d.task_id, f.project_id IS NOT DISTINCT FROM d.project_id
			  FROM files f LEFT JOIN file_folders d ON d.id = f.folder_id WHERE f.id = $1`, want.file).Scan(&id, &task, &sameProject); err != nil {
			t.Fatal(err)
		}
		if id.UUID != want.attachmentID || task.UUID != want.task || !sameProject {
			t.Errorf("%s: attachment_id = %s, in the folder of %s, same project %v; want %s, %s, true", name, id.UUID, task.UUID, sameProject, want.attachmentID, want.task)
		}
	}
	var left bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('task_attachments') IS NOT NULL OR to_regproc('file_on_task_attachment_delete') IS NOT NULL`).Scan(&left); err != nil || left {
		t.Errorf("the table or its trigger function is still there (err %v)", err)
	}
}

// Dropping the table also locks files, tasks and accounts, and moving a screenshot
// into a new task folder checks its project and parent folder. Running servers
// lock all of these in their own order. Neither side may deadlock, and an attachment that is
// about to commit must keep its id.
func TestDropTaskAttachmentsMigration_WaitsForWritesInFlight(t *testing.T) {
	const attach = `INSERT INTO task_attachments (id, task_id, file_id) SELECT '11111111-1111-1111-1111-111111111111', t.id, f.id FROM tasks t, files f WHERE t.task_number = 1 AND f.storage_key LIKE 'tasks/%'`
	for name, tc := range map[string]struct{ first, second string }{
		"file then attachment":    {`UPDATE files SET updated_at = NOW()`, attach},
		"attachment then file":    {attach, `UPDATE files SET updated_at = NOW()`},
		"task then attachment":    {`UPDATE tasks SET updated_at = NOW()`, attach},
		"account then attachment": {`SELECT id FROM accounts`, attach},
		"attachment then account": {attach, `UPDATE accounts SET name = name`},
		"project then attachment": {`SELECT id FROM projects FOR UPDATE`, attach},
		"folder then attachment":  {`SELECT id FROM file_folders FOR UPDATE`, attach},
	} {
		t.Run(name, func(t *testing.T) {
			db, sqlText := beforeMigration(t, dropTaskAttachmentsMigrationFile)
			fx := newAttachmentFixture(t, db)
			file := fx.file(t, "tasks/"+fx.task.String())
			fx.attach(t, fx.second, fx.file(t, "annotations"))

			migrateDuring(t, db, sqlText, tc.first, tc.second)

			var id uuid.NullUUID
			if err := db.QueryRowContext(t.Context(), `SELECT attachment_id FROM files WHERE id = $1`, file).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if id.UUID.String() != "11111111-1111-1111-1111-111111111111" {
				t.Errorf("attachment_id = %v, want the id of the row committed during the migration", id)
			}
		})
	}
}
