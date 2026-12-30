package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	filedom "github.com/Paca-AI/api/internal/domain/file"
)

func attachmentIDs(t *testing.T, repo *AttachmentRepository, task uuid.UUID) []uuid.UUID {
	t.Helper()
	page, _, total, err := repo.ListTaskAttachments(t.Context(), task, nil, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(page) {
		t.Fatalf("total = %d, listed %d", total, len(page))
	}
	ids := make([]uuid.UUID, len(page))
	for i, a := range page {
		ids[i] = a.ID
	}
	return ids
}

func taskFolderOf(t *testing.T, db *sqlx.DB, task uuid.UUID) (id uuid.UUID, name string) {
	t.Helper()
	if err := db.QueryRowContext(t.Context(), `SELECT id, name FROM file_folders WHERE task_id = $1`, task).Scan(&id, &name); err != nil {
		t.Fatalf("folder of task: %v", err)
	}
	return id, name
}

// A task's attachments are the files of its folder, subfolders included. A file
// with an attachment_id is known by that id, which existing links use.
func TestTaskAttachments_AreTheFilesOfTheTaskFolder(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAttachmentRepository(db)
	project := fx.project()
	task, other := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'a'), ($3,$2,2,'b')`, task, project, other)

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	at := func(file uuid.UUID, minute int) {
		pgExec(t, db, `UPDATE files SET created_at = $2 WHERE id = $1`, file, base.Add(time.Duration(minute)*time.Minute))
	}
	key := func(task uuid.UUID, name string) string {
		return "tasks/" + task.String() + "/" + uuid.NewString() + "/" + name
	}

	plain := addUploadedFile(t, db, key(task, "plain.txt"), "plain.txt", "text/plain")
	at(plain, 1)
	linked := addUploadedFile(t, db, key(task, "linked.txt"), "linked.txt", "text/plain")
	at(linked, 2)
	oldID := uuid.New()
	pgExec(t, db, `UPDATE files SET attachment_id = $2 WHERE id = $1`, linked, oldID)
	folder, _ := taskFolderOf(t, db, task)
	sub := uuid.New()
	pgExec(t, db, `INSERT INTO file_folders (id, project_id, parent_id, name) VALUES ($1,$2,$3,'Designs')`, sub, project, folder)
	nested := addUploadedFile(t, db, key(task, "nested.txt"), "nested.txt", "text/plain")
	pgExec(t, db, `UPDATE files SET folder_id = $2 WHERE id = $1`, nested, sub)
	at(nested, 3)
	// A screenshot moves into the folder of the task made from its annotation.
	shot := addUploadedFile(t, db, "annotations/"+uuid.NewString()+"/s.png", "s.png", "image/png")
	at(shot, 4)
	if err := repo.MoveFileToTaskFolder(t.Context(), task, shot); err != nil {
		t.Fatal(err)
	}
	if got := attachmentIDs(t, repo, task); !slices.Contains(got, shot) {
		t.Fatalf("attachments = %v, want the screenshot %s", got, shot)
	}
	// Another annotation can use the same screenshot. It stays on the first task.
	if err := repo.MoveFileToTaskFolder(t.Context(), other, shot); !errors.Is(err, attachmentdom.ErrFileNotFound) {
		t.Fatalf("move a file that is on a task: err = %v, want ErrFileNotFound", err)
	}
	if got := attachmentIDs(t, repo, other); len(got) != 0 {
		t.Fatalf("attachments of the other task = %v, want none", got)
	}
	if err := repo.MoveFileToTaskFolder(t.Context(), task, uuid.New()); !errors.Is(err, attachmentdom.ErrFileNotFound) {
		t.Fatalf("move an unknown file: err = %v, want ErrFileNotFound", err)
	}

	// Not listed: a pending upload, a trashed file, another task's file.
	pgExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, upload_status) VALUES ($1,$2,'b','p.txt','pending')`, uuid.New(), key(task, "p.txt"))
	trashed := addUploadedFile(t, db, key(task, "gone.txt"), "gone.txt", "text/plain")
	pgExec(t, db, `UPDATE files SET deleted_at = NOW() WHERE id = $1`, trashed)
	foreign := addUploadedFile(t, db, key(other, "other.txt"), "other.txt", "text/plain")

	want := []uuid.UUID{plain, oldID, nested, shot}
	if got := attachmentIDs(t, repo, task); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("attachments = %v, want %v (plain, linked, nested, screenshot)", got, want)
	}
	var paged []uuid.UUID
	var cursor *string
	for range 10 {
		page, more, _, err := repo.ListTaskAttachments(t.Context(), task, nil, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, page[0].ID)
		if !more {
			break
		}
		c := attachmentdom.EncodeCursor(page[0])
		cursor = &c
	}
	if fmt.Sprint(paged) != fmt.Sprint(want) {
		t.Fatalf("paged one by one = %v, want %v", paged, want)
	}

	for id, file := range map[uuid.UUID]uuid.UUID{plain: plain, oldID: linked, nested: nested, shot: shot} {
		a, err := repo.FindTaskAttachment(t.Context(), task, id)
		if err != nil || a.ID != id || a.TaskID != task || a.FileID != file || a.File == nil || a.File.ID != file {
			t.Fatalf("find %s = %+v, %v; want file %s", id, a, err, file)
		}
	}
	for name, id := range map[string]uuid.UUID{"trashed": trashed, "another task's": foreign, "unknown": uuid.New()} {
		if _, err := repo.FindTaskAttachment(t.Context(), task, id); !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
			t.Errorf("find %s file: err = %v, want ErrAttachmentNotFound", name, err)
		}
	}
}

// Deleting an attachment trashes its file; restoring the file puts it back on
// the task under the same id. An annotation still uses its screenshot, so that one
// goes back to the screenshots' folder instead.
func TestTaskAttachments_DeleteTrashesAndRestoreBringsBack(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo, files := NewAttachmentRepository(db), NewFileRepository(db)
	project := fx.project()
	task, other := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'a'), ($3,$2,2,'b')`, task, project, other)

	plain := addUploadedFile(t, db, "tasks/"+task.String()+"/x/a.txt", "a.txt", "text/plain")
	linked := addUploadedFile(t, db, "tasks/"+task.String()+"/y/b.txt", "b.txt", "text/plain")
	shot := addUploadedFile(t, db, "annotations/"+uuid.NewString()+"/s.png", "s.png", "image/png")
	oldID, shotID := uuid.New(), uuid.New()
	pgExec(t, db, `UPDATE files SET attachment_id = $2 WHERE id = $1`, linked, oldID)
	pgExec(t, db, `UPDATE files SET attachment_id = $2, project_id = $3 WHERE id = $1`, shot, shotID, project)
	if err := repo.MoveFileToTaskFolder(t.Context(), task, shot); err != nil {
		t.Fatal(err)
	}

	// Not through another task.
	for _, id := range []uuid.UUID{plain, oldID, shotID} {
		if err := repo.DeleteTaskAttachment(t.Context(), other, id); !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
			t.Fatalf("delete through another task: err = %v, want ErrAttachmentNotFound", err)
		}
	}
	if got := attachmentIDs(t, repo, task); len(got) != 3 {
		t.Fatalf("attachments = %v, want all three untouched", got)
	}

	for id, file := range map[uuid.UUID]uuid.UUID{plain: plain, oldID: linked} {
		if err := repo.DeleteTaskAttachment(t.Context(), task, id); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.FindTaskAttachment(t.Context(), task, id); !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
			t.Fatalf("deleted attachment still found: %v", err)
		}
		if err := repo.DeleteTaskAttachment(t.Context(), task, id); !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
			t.Fatalf("second delete: err = %v, want ErrAttachmentNotFound", err)
		}
		node, err := files.GetNode(t.Context(), file, uuid.Nil)
		if err != nil || node.DeletedAt == nil {
			t.Fatalf("file of a deleted attachment = %+v, %v; want it in the trash", node, err)
		}
		if _, err := files.Restore(t.Context(), node); err != nil {
			t.Fatal(err)
		}
		if a, err := repo.FindTaskAttachment(t.Context(), task, id); err != nil || a.FileID != file {
			t.Fatalf("restored attachment = %+v, %v; want it back under %s", a, err, id)
		}
	}

	if err := repo.DeleteTaskAttachment(t.Context(), task, shotID); err != nil {
		t.Fatal(err)
	}
	if got := attachmentIDs(t, repo, task); len(got) != 2 {
		t.Fatalf("attachments = %v, want the two files without the screenshot", got)
	}
	var back bool
	if err := db.GetContext(t.Context(), &back, `
		SELECT f.deleted_at IS NULL AND d.system_key = 'annotations' AND d.project_id = $2
		  FROM files f JOIN file_folders d ON d.id = f.folder_id WHERE f.id = $1`, shot, project); err != nil || !back {
		t.Fatalf("a screenshot removed from a task must go back to the screenshots' folder, not the trash (back=%v, err=%v)", back, err)
	}
}

// Making a task from an annotation moves the screenshot into the task's folder,
// where the task and Files both list it. Setting the same screenshot on the
// annotation again must not pull it back out.
func TestTaskAttachments_AnnotationScreenshotMovesToTheTask(t *testing.T) {
	f := newScopeFx(t)
	repo, files := NewAttachmentRepository(f.db), NewFileRepository(f.db)
	project := uuid.MustParse(fmt.Sprint(f.p))
	// The file was first used by an annotation of another project.
	elsewhere := uuid.New()
	pgExec(t, f.db, `INSERT INTO projects (id, name) VALUES ($1, 'Elsewhere')`, elsewhere)
	_, _, ids := f.annotations(1)
	shot := addUploadedFile(t, f.db, "annotations/"+uuid.NewString()+"/s.png", "s.png", "image/png")
	pgExec(t, f.db, `UPDATE files SET project_id = $2, folder_id = file_ensure_system_folder($2, 'annotations', 'Annotation screenshots') WHERE id = $1`, shot, elsewhere)
	pgExec(t, f.db, `UPDATE page_annotations SET screenshot_file_id = $2 WHERE id = $1`, ids[0], shot)
	task := uuid.New()
	pgExec(t, f.db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,900,'a')`, task, project)

	if err := repo.MoveFileToTaskFolder(t.Context(), task, shot); err != nil {
		t.Fatal(err)
	}
	pgExec(t, f.db, `UPDATE page_annotations SET screenshot_file_id = $2 WHERE id = $1`, ids[0], shot)

	if got := attachmentIDs(t, repo, task); len(got) != 1 || got[0] != shot {
		t.Fatalf("attachments = %v, want the screenshot %s", got, shot)
	}
	folder, _ := taskFolderOf(t, f.db, task)
	inFiles, _, err := files.List(t.Context(), filedom.ListParams{Scope: filedom.Scope{ProjectID: &project}, ParentID: &folder})
	if err != nil || len(inFiles) != 1 || inFiles[0].ID != shot {
		t.Fatalf("task folder in Files = %v, %v; want the screenshot", namesOf(inFiles), err)
	}

	// An unknown task must not cost the file its folder.
	if err := repo.MoveFileToTaskFolder(t.Context(), uuid.New(), shot); !errors.Is(err, attachmentdom.ErrFileNotFound) {
		t.Fatalf("move to an unknown task: err = %v, want ErrFileNotFound", err)
	}
	if got := attachmentIDs(t, repo, task); len(got) != 1 {
		t.Fatalf("attachments after the failed move = %v, want the screenshot still there", got)
	}
}

// Changing the project's prefix renames the task's folder instead of leaving it
// behind and starting a second one.
func TestTaskFolder_FollowsTheProjectPrefix(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	project, bystander := fx.project(), fx.project()
	pgExec(t, db, `UPDATE projects SET task_id_prefix = 'OLD' WHERE id = $1`, project)
	pgExec(t, db, `UPDATE projects SET task_id_prefix = 'STAY' WHERE id = $1`, bystander)
	task, theirs := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,7,'a'), ($3,$4,7,'b')`, task, project, theirs, bystander)
	addUploadedFile(t, db, "tasks/"+task.String()+"/x/a.txt", "a.txt", "text/plain")
	addUploadedFile(t, db, "tasks/"+theirs.String()+"/x/a.txt", "a.txt", "text/plain")
	before, name := taskFolderOf(t, db, task)
	if name != "OLD-7" {
		t.Fatalf("folder = %q, want OLD-7", name)
	}

	pgExec(t, db, `UPDATE projects SET task_id_prefix = 'NEW' WHERE id = $1`, project)
	addUploadedFile(t, db, "tasks/"+task.String()+"/y/b.txt", "b.txt", "text/plain")

	after, name := taskFolderOf(t, db, task)
	if after != before || name != "NEW-7" {
		t.Fatalf("folder = %s %q, want the same folder %s renamed NEW-7", after, name, before)
	}
	var folders int
	if err := db.GetContext(t.Context(), &folders, `SELECT COUNT(*) FROM file_folders WHERE project_id = $1 AND system_key = 'task'`, project); err != nil || folders != 1 {
		t.Fatalf("task folders = %d (err %v), want 1", folders, err)
	}
	if _, name := taskFolderOf(t, db, theirs); name != "STAY-7" {
		t.Fatalf("another project's folder = %q, want STAY-7", name)
	}
	if got := attachmentIDs(t, NewAttachmentRepository(db), task); len(got) != 2 {
		t.Fatalf("attachments = %v, want the files from before and after the change", got)
	}
}

// A file's task is the one whose folder holds it.
func TestFileRepository_RelationsFollowTheTaskFolder(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	project := fx.project()
	pgExec(t, db, `UPDATE projects SET task_id_prefix = 'PACA' WHERE id = $1`, project)
	task := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,3,'Ship')`, task, project)
	file := addUploadedFile(t, db, "tasks/"+task.String()+"/x/a.txt", "a.txt", "text/plain")
	folder, _ := taskFolderOf(t, db, task)
	sub := uuid.New()
	pgExec(t, db, `INSERT INTO file_folders (id, project_id, parent_id, name) VALUES ($1,$2,$3,'Designs')`, sub, project, folder)

	for _, where := range []uuid.UUID{folder, sub} {
		pgExec(t, db, `UPDATE files SET folder_id = $2 WHERE id = $1`, file, where)
		rel, err := NewFileRepository(db).Relations(t.Context(), project, file)
		if err != nil || rel.Task == nil || rel.Task.ID != task || rel.Task.Key != "PACA-3" {
			t.Fatalf("relations in folder %s = %+v, %v; want PACA-3", where, rel, err)
		}
	}
	pgExec(t, db, `UPDATE files SET folder_id = NULL WHERE id = $1`, file)
	if rel, err := NewFileRepository(db).Relations(t.Context(), project, file); err != nil || rel.Task != nil {
		t.Fatalf("relations outside the folder = %+v, %v; want no task", rel, err)
	}
}

// TaskFolder decides who may change an item and whose activity log says so.
func TestFileRepository_TaskFolder(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewFileRepository(db)
	project, elsewhere := fx.project(), fx.project()
	task := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'a')`, task, project)
	file := addUploadedFile(t, db, "tasks/"+task.String()+"/x/a.txt", "a.txt", "text/plain")
	folder, _ := taskFolderOf(t, db, task)
	sub, plain := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO file_folders (id, project_id, parent_id, name) VALUES ($1,$2,$3,'Designs'), ($4,$2,NULL,'Plain')`, sub, project, folder, plain)

	of := &filedom.TaskFolder{ID: folder, TaskID: task, Live: true}
	checkNode := func(what string, inProject, node uuid.UUID, want *filedom.TaskFolder) {
		t.Helper()
		got, err := repo.TaskFolder(t.Context(), inProject, node)
		if err != nil || (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatalf("%s: folder = %+v, %v; want %+v", what, got, err, want)
		}
	}
	check := func(what string, inProject uuid.UUID, want *filedom.TaskFolder) {
		t.Helper()
		checkNode(what, inProject, file, want)
	}
	checkNode("the task's folder itself", project, folder, of)
	checkNode("a subfolder", project, sub, of)
	checkNode("an ordinary folder", project, plain, nil)
	checkNode("an unknown id", project, uuid.New(), nil)
	check("in the task's folder", project, of)
	check("asked for another project", elsewhere, nil)
	pgExec(t, db, `UPDATE files SET upload_status = 'pending' WHERE id = $1`, file)
	check("still uploading", project, of)
	pgExec(t, db, `UPDATE files SET upload_status = 'uploaded', deleted_at = NOW() WHERE id = $1`, file)
	check("in the trash", project, of)
	pgExec(t, db, `UPDATE files SET deleted_at = NULL WHERE id = $1`, file)
	pgExec(t, db, `UPDATE files SET folder_id = $2 WHERE id = $1`, file, sub)
	check("in a subfolder", project, of)
	pgExec(t, db, `UPDATE files SET folder_id = $2 WHERE id = $1`, file, plain)
	check("in an ordinary folder", project, nil)
	pgExec(t, db, `UPDATE files SET folder_id = NULL WHERE id = $1`, file)
	check("in no folder", project, nil)
	pgExec(t, db, `UPDATE files SET folder_id = $2 WHERE id = $1`, file, folder)
	pgExec(t, db, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, task)
	check("the task is deleted", project, &filedom.TaskFolder{ID: folder, TaskID: task})
}

func TestFileRepository_RestoringAFileTwiceFails(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewFileRepository(db)
	project := fx.project()
	file := addUploadedFile(t, db, "files/"+project.String()+"/x/a.txt", "a.txt", "text/plain")
	pgExec(t, db, `UPDATE files SET deleted_at = NOW() WHERE id = $1`, file)
	trashed, err := repo.GetNode(t.Context(), file, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Restore(t.Context(), trashed); err != nil {
		t.Fatal(err)
	}
	// The second request read the file while it was still in the trash.
	if _, err := repo.Restore(t.Context(), trashed); !errors.Is(err, filedom.ErrNodeNotTrashed) {
		t.Fatalf("second restore = %v, want ErrNodeNotTrashed", err)
	}
}

// A file is purged only in the state it was read in, so of two requests for the
// same file one deletes it (and is the one the task's activity log names), and
// none destroys a file that was trashed or restored in between.
func TestFileRepository_PurgeLeavesAFileThatChangedSince(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	files, attachments := NewFileRepository(db), NewAttachmentRepository(db)
	project := fx.project()
	task := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'a')`, task, project)
	upload := func() *filedom.Node {
		t.Helper()
		id := addUploadedFile(t, db, "tasks/"+task.String()+"/"+uuid.NewString()+"/a.txt", "a.txt", "text/plain")
		return getNode(t, files, id)
	}

	t.Run("trashed by the task's own delete", func(t *testing.T) {
		n := upload()
		if err := attachments.DeleteTaskAttachment(t.Context(), task, n.ID); err != nil {
			t.Fatal(err)
		}
		if objs, err := files.PurgeSubtree(t.Context(), n); err != nil || len(objs) != 0 {
			t.Fatalf("purge = %v, %v; want nothing deleted", objs, err)
		}
		if got := getNode(t, files, n.ID); got.DeletedAt == nil {
			t.Fatal("the file should still be in the trash")
		}
	})

	t.Run("restored before the trash was emptied", func(t *testing.T) {
		n := upload()
		if err := attachments.DeleteTaskAttachment(t.Context(), task, n.ID); err != nil {
			t.Fatal(err)
		}
		trashed := getNode(t, files, n.ID)
		if _, err := files.Restore(t.Context(), trashed); err != nil {
			t.Fatal(err)
		}
		if objs, err := files.PurgeSubtree(t.Context(), trashed); err != nil || len(objs) != 0 {
			t.Fatalf("purge = %v, %v; want nothing deleted", objs, err)
		}
		if got := getNode(t, files, n.ID); got.DeletedAt != nil {
			t.Fatal("the restored file should still be live")
		}
	})

	t.Run("deleted by a request that is not finished yet", func(t *testing.T) {
		n := upload()
		tx, err := db.BeginTxx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(t.Context(), `DELETE FROM files WHERE id = $1`, n.ID); err != nil {
			t.Fatal(err)
		}
		type result struct {
			objs []filedom.StorageObject
			err  error
		}
		done := make(chan result, 1)
		go func() {
			objs, err := files.PurgeSubtree(context.Background(), n)
			done <- result{objs, err}
		}()
		waitForLockWaiter(t, db)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if r := <-done; r.err != nil || len(r.objs) != 0 {
			t.Fatalf("purge = %v, %v; want nothing deleted", r.objs, r.err)
		}
	})

	t.Run("the trash is still emptied", func(t *testing.T) {
		n := upload()
		if err := attachments.DeleteTaskAttachment(t.Context(), task, n.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := files.PurgeTrashedBefore(t.Context(), time.Now().Add(time.Minute), 100); err != nil {
			t.Fatal(err)
		}
		if _, err := files.GetNode(t.Context(), n.ID, uuid.Nil); !errors.Is(err, filedom.ErrNodeNotFound) {
			t.Fatalf("expired file = %v, want it gone", err)
		}
	})
}

func getNode(t *testing.T, files *FileRepository, id uuid.UUID) *filedom.Node {
	t.Helper()
	n, err := files.GetNode(t.Context(), id, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// waitForLockWaiter returns once a query of this database waits for a lock.
func waitForLockWaiter(t *testing.T, db *sqlx.DB) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := db.GetContext(t.Context(), &waiting, `
			SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
	}
	t.Fatal("no query ever waited for the lock")
}
