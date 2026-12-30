package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
	filedom "github.com/Paca-AI/api/internal/domain/file"
)

// taskFilesFx is a project with two tasks, each with a folder.
type taskFilesFx struct {
	t                  *testing.T
	db                 *sqlx.DB
	files              *FileRepository
	attachments        *AttachmentRepository
	project, user      uuid.UUID
	task, other        uuid.UUID
	folder, otherFiles uuid.UUID
}

func newTaskFilesFx(t *testing.T) *taskFilesFx {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	f := &taskFilesFx{t: t, db: db, files: NewFileRepository(db), attachments: NewAttachmentRepository(db),
		project: fx.project(), user: fx.user(false), task: uuid.New(), other: uuid.New()}
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'a'), ($3,$2,2,'b')`, f.task, f.project, f.other)
	pgExec(t, db, `SELECT file_ensure_task_folder($1), file_ensure_task_folder($2)`, f.task, f.other)
	f.folder, _ = taskFolderOf(t, db, f.task)
	f.otherFiles, _ = taskFolderOf(t, db, f.other)
	return f
}

func (f *taskFilesFx) node(id uuid.UUID) *filedom.Node { return getNode(f.t, f.files, id) }

func (f *taskFilesFx) mkdir(name string, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	n := &filedom.Node{ID: uuid.New(), ProjectID: &f.project, ParentID: parent, Kind: filedom.KindFolder, Name: name, CreatedBy: &f.user, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := f.files.CreateFolder(f.t.Context(), n); err != nil {
		f.t.Fatal(err)
	}
	return n.ID
}

// attach adds a file to the task, in a folder.
func (f *taskFilesFx) attach(name string, folder uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := addUploadedFile(f.t, f.db, "tasks/"+f.task.String()+"/"+uuid.NewString()+"/"+name, name, "text/plain")
	pgExec(f.t, f.db, `UPDATE files SET folder_id = $2 WHERE id = $1`, id, folder)
	return id
}

// upload adds a file to the project's Files, in a folder or at the root (nil).
func (f *taskFilesFx) upload(name string, folder *uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := addUploadedFile(f.t, f.db, "files/"+f.project.String()+"/"+uuid.NewString()+"/"+name, name, "text/plain")
	pgExec(f.t, f.db, `UPDATE files SET project_id = $2, folder_id = $3 WHERE id = $1`, id, f.project, folder)
	return id
}

func (f *taskFilesFx) move(id uuid.UUID, to *uuid.UUID) error {
	f.t.Helper()
	return f.files.Move(context.Background(), f.node(id), to, nil)
}

func (f *taskFilesFx) trash(id uuid.UUID, force bool) (filedom.AttachmentChange, error) {
	return f.files.Trash(context.Background(), f.node(id), f.user, time.Now(), force)
}

func (f *taskFilesFx) wantAttached(what string, task uuid.UUID, want ...uuid.UUID) {
	f.t.Helper()
	got := attachmentIDs(f.t, f.attachments, task)
	slices.SortFunc(got, compareUUID)
	slices.SortFunc(want, compareUUID)
	if !slices.Equal(got, want) {
		f.t.Fatalf("%s: attachments = %v, want %v", what, got, want)
	}
}

func (f *taskFilesFx) wantChange(what string, got filedom.AttachmentChange, task *uuid.UUID, names ...string) {
	f.t.Helper()
	files := namesOf(got.Files)
	slices.Sort(files)
	if (got.Task == nil) != (task == nil) || (task != nil && *got.Task != *task) || !slices.Equal(files, names) {
		f.t.Fatalf("%s: task %v %q, want %v %q", what, got.Task, files, task, names)
	}
}

func compareUUID(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }

// A task's attachments are what was uploaded to it, so what is in its folder
// moves only between its own folders.
func TestTaskSubfolders_MoveStaysInTheTask(t *testing.T) {
	f := newTaskFilesFx(t)
	designs, old := f.mkdir("Designs", &f.folder), f.mkdir("Old", &f.folder)
	file := f.attach("a.txt", f.folder)
	specs, drafts := f.mkdir("Specs", nil), f.mkdir("Drafts", nil)
	plain := f.upload("plan.txt", &specs)

	for _, to := range []uuid.UUID{designs, f.folder, old} {
		if err := f.move(file, &to); err != nil {
			t.Fatalf("within the task: %v", err)
		}
		if n := f.node(file); *n.ParentID != to {
			t.Fatalf("file is in %v, want %v", n.ParentID, to)
		}
	}
	if err := f.move(old, &designs); err != nil {
		t.Fatalf("a folder within the task: %v", err)
	}
	f.wantAttached("within the task", f.task, file)
	if err := f.move(plain, &drafts); err != nil {
		t.Fatalf("between project folders: %v", err)
	}

	for _, tc := range []struct {
		what string
		id   uuid.UUID
		to   *uuid.UUID
	}{
		{"a file to another task", file, &f.otherFiles},
		{"a file to a project folder", file, &specs},
		{"a file to the project's root", file, nil},
		{"a folder to another task", designs, &f.otherFiles},
		{"a folder to the project's root", designs, nil},
		{"a project file onto a task", plain, &f.folder},
		{"a project file into a subfolder", plain, &designs},
		{"a project folder onto a task", specs, &f.folder},
	} {
		before := f.node(tc.id)
		name := "renamed"
		if err := f.files.Move(t.Context(), before, tc.to, &name); !errors.Is(err, filedom.ErrMoveAcrossTask) {
			t.Errorf("%s = %v, want ErrMoveAcrossTask", tc.what, err)
		}
		if after := f.node(tc.id); after.Name != before.Name || (after.ParentID == nil) != (before.ParentID == nil) || (after.ParentID != nil && *after.ParentID != *before.ParentID) {
			t.Errorf("%s: now %q in %v, want it untouched", tc.what, after.Name, after.ParentID)
		}
	}

	// A move that goes through renames in the same step.
	name := "b.txt"
	if err := f.files.Move(t.Context(), f.node(file), &f.folder, &name); err != nil {
		t.Fatal(err)
	}
	if n := f.node(file); n.Name != name || *n.ParentID != f.folder {
		t.Fatalf("moved to %v as %q, want the task's folder and %q", n.ParentID, n.Name, name)
	}
}

// A folder of a task that still has files is only deleted when forced, and
// comes back with its files.
func TestTaskSubfolders_TrashAndRestore(t *testing.T) {
	f := newTaskFilesFx(t)
	sub := f.mkdir("Designs", &f.folder)
	deep := f.mkdir("Old", &sub)

	// Folders alone, or an upload that never finished, are nothing to lose.
	pending := f.attach("pending.txt", deep)
	pgExec(t, f.db, `UPDATE files SET upload_status = 'pending' WHERE id = $1`, pending)
	c, err := f.trash(sub, false)
	if err != nil {
		t.Fatalf("empty folder: %v", err)
	}
	f.wantChange("empty folder", c, &f.task)
	if _, err := f.files.Restore(t.Context(), f.node(sub)); err != nil {
		t.Fatal(err)
	}

	file := f.attach("a.txt", deep)
	shot := f.attach("shot.png", sub)
	pgExec(t, f.db, `UPDATE files SET source = 'annotation' WHERE id = $1`, shot)
	if _, err := f.trash(sub, false); !errors.Is(err, filedom.ErrFolderNotEmpty) {
		t.Fatalf("folder with files = %v, want ErrFolderNotEmpty", err)
	}
	f.wantAttached("refused", f.task, file, shot)
	if n := f.node(sub); n.DeletedAt != nil {
		t.Fatal("a refused delete must leave the folder where it is")
	}

	if c, err = f.trash(sub, true); err != nil {
		t.Fatal(err)
	}
	f.wantChange("forced", c, &f.task, "a.txt", "shot.png")
	f.wantAttached("forced", f.task)
	if n := f.node(file); n.DeletedAt == nil {
		t.Fatal("the file should be in the trash with its folder")
	}
	// Its annotation still uses the screenshot, and the trash is emptied.
	if n := f.node(shot); n.DeletedAt != nil || n.ParentSystemKey != filedom.SystemKeyAnnotations {
		t.Fatalf("screenshot: deleted %v, in %q; want it back with the screenshots", n.DeletedAt, n.ParentSystemKey)
	}

	if c, err = f.files.Restore(t.Context(), f.node(sub)); err != nil {
		t.Fatal(err)
	}
	f.wantChange("restored", c, &f.task, "a.txt")
	f.wantAttached("restored", f.task, file)

	// Outside the tasks a folder goes to the trash with its files, as ever.
	specs := f.mkdir("Specs", nil)
	f.upload("plan.txt", &specs)
	if c, err = f.trash(specs, false); err != nil {
		t.Fatalf("project folder with files: %v", err)
	}
	f.wantChange("project folder", c, nil, "plan.txt")
}

// A file goes back to its task even when its subfolder was deleted too.
func TestTaskSubfolders_RestoreWithoutTheSubfolder(t *testing.T) {
	f := newTaskFilesFx(t)
	sub := f.mkdir("Designs", &f.folder)
	deep := f.mkdir("Old", &sub)
	file := f.attach("a.txt", sub)
	for _, id := range []uuid.UUID{file, deep, sub} {
		if _, err := f.trash(id, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []uuid.UUID{file, deep} {
		if _, err := f.files.Restore(t.Context(), f.node(id)); err != nil {
			t.Fatal(err)
		}
		if n := f.node(id); n.ParentID == nil || *n.ParentID != f.folder {
			t.Fatalf("%s restored to %v, want the task's folder", n.Name, n.ParentID)
		}
	}
	f.wantAttached("restored", f.task, file)
}

// request starts another request: a transaction, with the lock of the project's
// folders if it changes them. Its changes are not finished before it commits.
func (f *taskFilesFx) request(lock bool, change string, args ...any) *sqlx.Tx {
	f.t.Helper()
	tx, err := f.db.BeginTxx(f.t.Context(), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = tx.Rollback() })
	if lock {
		if err := lockFolders(f.t.Context(), tx, &f.project); err != nil {
			f.t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(f.t.Context(), change, args...); err != nil {
		f.t.Fatal(err)
	}
	return tx
}

// waiting starts do and returns once it waits for the other request.
func (f *taskFilesFx) waiting(do func() error) <-chan error {
	f.t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	waitForLockWaiter(f.t, f.db)
	return done
}

// during runs do while another request makes a change, and returns its result.
func (f *taskFilesFx) during(lock bool, do func() error, change string, args ...any) error {
	f.t.Helper()
	tx := f.request(lock, change, args...)
	done := f.waiting(do)
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	return <-done
}

// Whether a folder is empty is decided together with its delete: a file that
// arrives meanwhile either stops the delete or stays where it was.
func TestTaskSubfolders_TrashDoesNotLoseAFileThatArrivesMeanwhile(t *testing.T) {
	f := newTaskFilesFx(t)
	trash := func(id uuid.UUID) func() error {
		return func() error { _, err := f.trash(id, false); return err }
	}

	t.Run("a file is being moved in", func(t *testing.T) {
		sub, file := f.mkdir("In", &f.folder), f.attach("in.txt", f.folder)
		if err := f.during(true, trash(sub), `UPDATE files SET folder_id = $2 WHERE id = $1`, file, sub); !errors.Is(err, filedom.ErrFolderNotEmpty) {
			t.Fatalf("trash = %v, want ErrFolderNotEmpty", err)
		}
	})
	t.Run("the folder is being deleted", func(t *testing.T) {
		sub, file := f.mkdir("Out", &f.folder), f.node(f.attach("out.txt", f.folder))
		err := f.during(true, func() error { return f.files.Move(context.Background(), file, &sub, nil) },
			`UPDATE file_folders SET deleted_at = NOW() WHERE id = $1`, sub)
		if !errors.Is(err, filedom.ErrNodeTrashed) {
			t.Fatalf("move = %v, want ErrNodeTrashed", err)
		}
		if n := f.node(file.ID); n.ParentID == nil || *n.ParentID != f.folder {
			t.Fatalf("file is in %v, want it still in the task's folder", n.ParentID)
		}
		if err := f.files.CreateFolder(t.Context(), &filedom.Node{ID: uuid.New(), ProjectID: &f.project, ParentID: &sub, Name: "late"}); !errors.Is(err, filedom.ErrNodeTrashed) {
			t.Fatalf("new folder in it = %v, want ErrNodeTrashed", err)
		}
	})
	// Finishing an upload does not take the lock: the row it writes decides.
	t.Run("an upload is being finished", func(t *testing.T) {
		sub := f.mkdir("Up", &f.folder)
		file := f.attach("up.txt", sub)
		pgExec(t, f.db, `UPDATE files SET upload_status = 'pending' WHERE id = $1`, file)
		if err := f.during(false, trash(sub), `UPDATE files SET upload_status = 'uploaded' WHERE id = $1`, file); !errors.Is(err, filedom.ErrFolderNotEmpty) {
			t.Fatalf("trash = %v, want ErrFolderNotEmpty", err)
		}
	})
}

// The task card reads the folders with what the task may show, not through Files.
func TestTaskSubfolders_ListForTheTask(t *testing.T) {
	f := newTaskFilesFx(t)
	bare := uuid.New()
	pgExec(t, f.db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,3,'c')`, bare, f.project)
	zebra, apple := f.mkdir("Zebra", &f.folder), f.mkdir("apple", &f.folder)
	mid := f.mkdir("mid", &zebra)
	gone := f.mkdir("Gone", &f.folder)
	if _, err := f.trash(gone, false); err != nil {
		t.Fatal(err)
	}
	f.mkdir("Elsewhere", &f.otherFiles)
	one, two := f.attach("one.txt", mid), f.attach("two.txt", mid)
	top := f.attach("top.txt", f.folder)
	pgExec(t, f.db, `UPDATE files SET upload_status = 'pending' WHERE id = $1`, f.attach("pending.txt", mid))
	pgExec(t, f.db, `UPDATE files SET deleted_at = NOW() WHERE id = $1`, f.attach("gone.txt", mid))

	got, err := f.files.TaskFolders(t.Context(), f.project, f.task)
	if err != nil || got.RootID == nil || *got.RootID != f.folder {
		t.Fatalf("folders = %+v, %v; want root %s", got, err, f.folder)
	}
	want := []filedom.TaskSubfolder{
		{ID: apple, ParentID: f.folder, Name: "apple"},
		{ID: mid, ParentID: zebra, Name: "mid", FileCount: 2},
		{ID: zebra, ParentID: f.folder, Name: "Zebra"},
	}
	if !slices.Equal(got.Folders, want) {
		t.Fatalf("folders = %+v, want %+v", got.Folders, want)
	}

	for what, tc := range map[string]struct {
		folder uuid.UUID
		files  []uuid.UUID
	}{"a folder": {mid, []uuid.UUID{one, two}}, "the task's own folder": {f.folder, []uuid.UUID{top}}, "an empty one": {zebra, nil}} {
		page, more, total, err := f.attachments.ListTaskAttachments(t.Context(), f.task, &tc.folder, nil, 1)
		if err != nil || total != len(tc.files) || more != (len(tc.files) > 1) || len(page) != min(1, len(tc.files)) {
			t.Fatalf("%s: %d of %d files, more %v, %v; want %d", what, len(page), total, more, err, len(tc.files))
		}
		for _, a := range page {
			if !slices.Contains(tc.files, a.FileID) {
				t.Errorf("%s: lists %s", what, a.File.FileName)
			}
		}
		if more {
			cursor := attachmentdom.EncodeCursor(page[0])
			if page, more, total, err = f.attachments.ListTaskAttachments(t.Context(), f.task, &tc.folder, &cursor, 1); err != nil || len(page) != 1 || more || total != len(tc.files) {
				t.Errorf("%s, next page: %d files, more %v, total %d, %v", what, len(page), more, total, err)
			}
		}
	}

	// A task nobody attached anything to has no folder until it is needed.
	if got, err := f.files.TaskFolders(t.Context(), f.project, bare); err != nil || got.RootID != nil || len(got.Folders) != 0 {
		t.Fatalf("folders of a task with none = %+v, %v", got, err)
	}
	root, err := f.files.EnsureTaskFolder(t.Context(), f.project, bare)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := f.files.EnsureTaskFolder(t.Context(), f.project, bare); err != nil || again != root {
		t.Fatalf("second time = %s, %v; want the same folder %s", again, err, root)
	}
	if got, err := f.files.TaskFolders(t.Context(), f.project, bare); err != nil || got.RootID == nil || *got.RootID != root {
		t.Fatalf("folders after that = %+v, %v; want root %s", got, err, root)
	}

	// Not through another project, and not for a deleted task.
	pgExec(t, f.db, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, f.other)
	for what, ids := range map[string][2]uuid.UUID{"another project": {uuid.New(), f.task}, "a deleted task": {f.project, f.other}, "an unknown task": {f.project, uuid.New()}} {
		if _, err := f.files.TaskFolders(t.Context(), ids[0], ids[1]); !errors.Is(err, attachmentdom.ErrTaskNotInProject) {
			t.Errorf("%s: list = %v, want ErrTaskNotInProject", what, err)
		}
		if _, err := f.files.EnsureTaskFolder(t.Context(), ids[0], ids[1]); !errors.Is(err, attachmentdom.ErrTaskNotInProject) {
			t.Errorf("%s: ensure = %v, want ErrTaskNotInProject", what, err)
		}
	}
}

// An upload on the task can go straight into one of its subfolders, and each
// attachment says which folder it is in, so that a client can draw the tree.
func TestTaskSubfolders_UploadIntoOne(t *testing.T) {
	f := newTaskFilesFx(t)
	sub := f.mkdir("Designs", &f.folder)
	deep, gone := f.mkdir("Old", &sub), f.mkdir("Gone", &f.folder)
	if _, err := f.trash(gone, false); err != nil {
		t.Fatal(err)
	}
	for what, tc := range map[string]struct {
		folder uuid.UUID
		want   bool
	}{
		"the task's folder":     {f.folder, true},
		"a nested folder":       {deep, true},
		"another task's folder": {f.otherFiles, false},
		"a project folder":      {f.mkdir("Specs", nil), false},
		"a trashed folder":      {gone, false},
		"an unknown folder":     {uuid.New(), false},
	} {
		if got, err := f.attachments.TaskHasFolder(t.Context(), f.task, tc.folder); err != nil || got != tc.want {
			t.Errorf("%s: %v, %v; want %v", what, got, err, tc.want)
		}
	}

	for name, tc := range map[string]struct {
		folder *uuid.UUID
		in     uuid.UUID
		path   []attachmentdom.Folder
	}{
		"top.txt":  {nil, f.folder, []attachmentdom.Folder{}},
		"deep.txt": {&deep, deep, []attachmentdom.Folder{{ID: sub, Name: "Designs"}, {ID: deep, Name: "Old"}}},
	} {
		id := uuid.New()
		if err := f.attachments.CreateFile(t.Context(), &attachmentdom.File{ID: id, StorageKey: "tasks/" + f.task.String() + "/" + id.String() + "/" + name, Bucket: "b",
			FileName: name, ContentType: "text/plain", FileSize: 1, UploadStatus: attachmentdom.UploadStatusPending, FolderID: tc.folder, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := f.attachments.UpdateFileStatus(t.Context(), id, attachmentdom.UploadStatusUploaded, nil); err != nil {
			t.Fatal(err)
		}
		a, err := f.attachments.FindTaskAttachment(t.Context(), f.task, id)
		if err != nil {
			t.Fatal(err)
		}
		if a.File.FolderID == nil || *a.File.FolderID != tc.in || !slices.Equal(a.FolderPath, tc.path) {
			t.Errorf("%s is in %v %v, want %v %v", name, a.File.FolderID, a.FolderPath, tc.in, tc.path)
		}
	}

	// An upload that was trashed with its folder is not finished.
	pending := f.attach("late.txt", gone)
	pgExec(t, f.db, `UPDATE files SET upload_status = 'pending', deleted_at = NOW() WHERE id = $1`, pending)
	if err := f.attachments.UpdateFileStatus(t.Context(), pending, attachmentdom.UploadStatusUploaded, nil); !errors.Is(err, attachmentdom.ErrFileNotFound) {
		t.Errorf("finish a trashed upload = %v, want ErrFileNotFound", err)
	}
}

// Both read the folders before they wait for each other, so what they decided
// then may no longer hold.
func TestFolders_WritesLookAgainOnceTheyHaveTheLock(t *testing.T) {
	f := newTaskFilesFx(t)
	const trashFolder = `UPDATE file_folders SET deleted_at = NOW() WHERE id = $1`

	t.Run("two folders moved into each other", func(t *testing.T) {
		a, b := f.mkdir("A", &f.folder), f.node(f.mkdir("B", &f.folder))
		err := f.during(true, func() error { return f.files.Move(context.Background(), b, &a, nil) },
			`UPDATE file_folders SET parent_id = $2 WHERE id = $1`, a, b.ID)
		if !errors.Is(err, filedom.ErrMoveIntoSelf) {
			t.Fatalf("second move = %v, want ErrMoveIntoSelf", err)
		}
		if n := f.node(b.ID); n.ParentID == nil || *n.ParentID != f.folder {
			t.Fatalf("B is in %v, want it still in the task's folder", n.ParentID)
		}
	})
	t.Run("a folder made in one that is being deleted", func(t *testing.T) {
		sub := f.mkdir("Sub", &f.folder)
		err := f.during(true, func() error {
			return f.files.CreateFolder(context.Background(), &filedom.Node{ID: uuid.New(), ProjectID: &f.project, ParentID: &sub, Name: "late"})
		}, trashFolder, sub)
		if !errors.Is(err, filedom.ErrNodeTrashed) {
			t.Fatalf("new folder = %v, want ErrNodeTrashed", err)
		}
	})
	t.Run("a file restored into a folder that is being deleted", func(t *testing.T) {
		sub := f.mkdir("Sub", &f.folder)
		file := f.attach("back.txt", sub)
		if _, err := f.trash(file, false); err != nil {
			t.Fatal(err)
		}
		trashed := f.node(file)
		if err := f.during(true, func() error { _, err := f.files.Restore(context.Background(), trashed); return err }, trashFolder, sub); err != nil {
			t.Fatal(err)
		}
		if n := f.node(file); n.DeletedAt != nil || n.ParentID == nil || *n.ParentID != f.folder {
			t.Fatalf("restored to %v (deleted %v), want the task's folder", n.ParentID, n.DeletedAt)
		}
	})
	t.Run("a folder purged while it is being restored", func(t *testing.T) {
		sub := f.mkdir("Sub", &f.folder)
		file := f.attach("kept.txt", sub)
		if _, err := f.trash(sub, true); err != nil {
			t.Fatal(err)
		}
		trashed := f.node(sub)
		var objs []filedom.StorageObject
		// Restore brings back the files before their folder.
		tx := f.request(true, `UPDATE files SET deleted_at = NULL WHERE id = $1`, file)
		done := f.waiting(func() (err error) { objs, err = f.files.PurgeSubtree(context.Background(), trashed); return err })
		if _, err := tx.ExecContext(t.Context(), `UPDATE file_folders SET deleted_at = NULL WHERE id = $1`, sub); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil || len(objs) != 0 {
			t.Fatalf("purge = %v, %v; want nothing deleted", objs, err)
		}
		if n := f.node(file); n.DeletedAt != nil {
			t.Fatal("the restored file should be live")
		}
		// Deleted once more, it has its 30 days again.
		if _, err := f.trash(sub, true); err != nil {
			t.Fatal(err)
		}
		if objs, err := f.files.PurgeSubtree(t.Context(), trashed); err != nil || len(objs) != 0 {
			t.Fatalf("purge of the earlier delete = %v, %v; want nothing deleted", objs, err)
		}
		if objs, err := f.files.PurgeSubtree(t.Context(), f.node(sub)); err != nil || len(objs) != 1 {
			t.Fatalf("purge = %v, %v; want the one file", objs, err)
		}
	})
}

// Older versions could leave two folders inside each other. Deleting them ends.
// A screenshot joins and leaves a task without the folder lock.
func TestMove_SeesThatAScreenshotJustLeftItsTask(t *testing.T) {
	f := newTaskFilesFx(t)
	sub := f.mkdir("Sub", &f.folder)
	shot := addUploadedFile(t, f.db, "annotations/"+uuid.NewString()+"/s.png", "s.png", "image/png")
	if err := f.attachments.MoveFileToTaskFolder(t.Context(), f.task, shot); err != nil {
		t.Fatal(err)
	}
	node := f.node(shot)

	err := f.during(false, func() error { return f.files.Move(context.Background(), node, &sub, nil) },
		`UPDATE files SET folder_id = file_ensure_system_folder($2, 'annotations', 'Annotation screenshots') WHERE id = $1`, shot, f.project)
	if !errors.Is(err, filedom.ErrMoveAcrossTask) {
		t.Fatalf("move = %v, want ErrMoveAcrossTask", err)
	}
	f.wantAttached("the screenshot that was taken off", f.task)
}

func TestFolders_ALoopCanBeDeleted(t *testing.T) {
	f := newTaskFilesFx(t)
	a := f.mkdir("A", nil)
	b := f.mkdir("B", &a)
	pgExec(t, f.db, `UPDATE file_folders SET parent_id = $2 WHERE id = $1`, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := f.files.IsSelfOrDescendant(ctx, f.folder, a); err != nil {
		t.Fatalf("look above it: %v", err)
	}
	if _, err := f.files.Trash(ctx, f.node(a), f.user, time.Now(), false); err != nil {
		t.Fatalf("trash: %v", err)
	}
	if _, err := f.files.Restore(ctx, f.node(a)); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if n := f.node(b); n.DeletedAt != nil {
		t.Fatal("B should be back with A")
	}
	pgExec(t, f.db, `UPDATE file_folders SET parent_id = $2 WHERE id = $1`, a, b)
	if _, err := f.files.PurgeSubtree(ctx, f.node(a)); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if _, err := f.files.GetNode(ctx, b, uuid.Nil); !errors.Is(err, filedom.ErrNodeNotFound) {
		t.Fatalf("B after the purge = %v, want it gone", err)
	}
}

// The docs API writes the same folders as Files, so its writes wait for those of
// Files as well.
func TestFolders_DocumentationWritesWaitForFiles(t *testing.T) {
	f := newTaskFilesFx(t)
	docs, ctx := NewDocumentRepository(f.db), context.Background()
	guide := func(name string, parent *uuid.UUID) *docdom.DocFolder {
		return &docdom.DocFolder{ID: uuid.New(), ProjectID: f.project, ParentID: parent, Name: name, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	}
	added := func(name string) uuid.UUID {
		t.Helper()
		g := guide(name, nil)
		if err := docs.CreateFolder(ctx, g); err != nil {
			t.Fatal(err)
		}
		return g.ID
	}

	renamed, deleted := added("Renamed"), added("Deleted")
	for name, do := range map[string]func() error{
		"create": func() error { return docs.CreateFolder(ctx, guide("New", nil)) },
		"update": func() error {
			_, err := docs.UpdateFolderAtomic(ctx, renamed, func(cur *docdom.DocFolder, _ func(uuid.UUID) (*docdom.DocFolder, error)) error {
				cur.Name = "Renamed again"
				return nil
			})
			return err
		},
		"delete": func() error { return docs.DeleteFolder(ctx, deleted) },
	} {
		t.Run(name, func(t *testing.T) {
			tx := f.request(true, `SELECT 1`)
			done := f.waiting(do)
			// As Trash and purgeTx go on: the other order would deadlock here.
			if err := lockDocSeq(ctx, tx, f.project.String()); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}

	t.Run("a file moved into a folder that is deleted next goes with it", func(t *testing.T) {
		folder, file := added("Guides"), f.upload("plan.txt", nil)
		if err := f.during(true, func() error { return docs.DeleteFolder(ctx, folder) },
			`UPDATE files SET folder_id = $2 WHERE id = $1`, file, folder); err != nil {
			t.Fatal(err)
		}
		if n := f.node(file); n.DeletedAt == nil {
			t.Fatal("the file is live in a folder that is in the trash")
		}
	})
	t.Run("a folder made in one that was just deleted", func(t *testing.T) {
		parent := added("Guides")
		if err := f.during(true, func() error { return docs.CreateFolder(ctx, guide("Late", &parent)) },
			`UPDATE file_folders SET deleted_at = NOW() WHERE id = $1`, parent); !errors.Is(err, docdom.ErrFolderNotFound) {
			t.Fatalf("new folder = %v, want ErrFolderNotFound", err)
		}
	})
}
