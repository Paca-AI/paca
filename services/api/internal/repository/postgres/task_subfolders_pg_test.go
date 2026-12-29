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

func (f *taskFilesFx) move(id uuid.UUID, to *uuid.UUID) filedom.AttachmentChange {
	f.t.Helper()
	c, err := f.files.Move(f.t.Context(), f.node(id), to)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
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

func (f *taskFilesFx) wantChange(what string, got filedom.AttachmentChange, from, to *uuid.UUID, names ...string) {
	f.t.Helper()
	files := namesOf(got.Files)
	slices.Sort(files)
	same := func(a, b *uuid.UUID) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	if !same(got.From, from) || !same(got.To, to) || !slices.Equal(files, names) {
		f.t.Fatalf("%s: %v -> %v %q, want %v -> %v %q", what, got.From, got.To, files, from, to, names)
	}
}

func compareUUID(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }

// Moving a file or a folder with files changes whose attachments they are, and
// Move reports it for the tasks' activity logs.
func TestTaskSubfolders_Move(t *testing.T) {
	f := newTaskFilesFx(t)
	sub := f.mkdir("Designs", &f.folder)
	file := f.attach("a.txt", f.folder)

	f.wantChange("within the task", f.move(file, &sub), nil, nil)
	f.wantAttached("within the task", f.task, file)
	f.wantChange("to another task", f.move(file, &f.otherFiles), &f.task, &f.other, "a.txt")
	f.wantAttached("the task it left", f.task)
	f.wantAttached("the task it joined", f.other, file)

	f.wantChange("out to the project root", f.move(file, nil), &f.other, nil, "a.txt")
	f.wantAttached("moved out", f.other)
	root, _, err := f.files.List(t.Context(), filedom.ListParams{Scope: filedom.Scope{ProjectID: &f.project}})
	if err != nil || !slices.Contains(namesOf(root), "a.txt") {
		t.Fatalf("project root = %q, %v; want the file moved there", namesOf(root), err)
	}

	// A project folder with files, one of them in a subfolder. A pending upload
	// and a file in the trash are no attachments.
	specs := f.mkdir("Specs", nil)
	deep := f.mkdir("Old", &specs)
	f.move(file, &specs)
	nested := f.attach("b.txt", deep)
	gone, pending := f.attach("gone.txt", specs), f.attach("pending.txt", specs)
	pgExec(t, f.db, `UPDATE files SET deleted_at = NOW() WHERE id = $1`, gone)
	pgExec(t, f.db, `UPDATE files SET upload_status = 'pending' WHERE id = $1`, pending)
	f.wantChange("a folder in", f.move(specs, &f.folder), nil, &f.task, "a.txt", "b.txt")
	f.wantAttached("a folder in", f.task, file, nested)
	f.wantChange("a folder out", f.move(specs, nil), &f.task, nil, "a.txt", "b.txt")
	f.wantAttached("a folder out", f.task)

	// Nobody sees a deleted task's log.
	pgExec(t, f.db, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, f.other)
	f.wantChange("into a deleted task's folder", f.move(file, &f.otherFiles), nil, nil)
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
	f.wantChange("empty folder", c, &f.task, nil)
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
	f.wantChange("forced", c, &f.task, nil, "a.txt", "shot.png")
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
	f.wantChange("restored", c, nil, &f.task, "a.txt")
	f.wantAttached("restored", f.task, file)

	// Outside the tasks a folder goes to the trash with its files, as ever.
	specs := f.mkdir("Specs", nil)
	f.move(file, &specs)
	if c, err = f.trash(specs, false); err != nil {
		t.Fatalf("project folder with files: %v", err)
	}
	f.wantChange("project folder", c, nil, nil, "a.txt")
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
		err := f.during(true, func() error { _, err := f.files.Move(context.Background(), file, &sub); return err },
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
		err := f.during(true, func() error { _, err := f.files.Move(context.Background(), b, &a); return err },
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

// A page comment keeps its screenshot whichever way the folder it was moved to
// is deleted.
func TestScreenshot_SurvivesTheDeleteOfItsFolder(t *testing.T) {
	f := newTaskFilesFx(t)
	shot := f.attach("shot.png", f.folder)
	pgExec(t, f.db, `UPDATE files SET source = 'annotation' WHERE id = $1`, shot)
	wantBack := func(how string) {
		t.Helper()
		n, err := f.files.GetNode(t.Context(), shot, uuid.Nil)
		if err != nil || n.DeletedAt != nil || n.ParentSystemKey != filedom.SystemKeyAnnotations {
			t.Fatalf("%s: screenshot = %+v, %v; want it back with the screenshots", how, n, err)
		}
	}

	docs := &docdom.DocFolder{ID: uuid.New(), ProjectID: f.project, Name: "Guides", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	repo := NewDocumentRepository(f.db)
	if err := repo.CreateFolder(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	f.move(shot, &docs.ID)
	other := f.attach("other.txt", docs.ID)
	if err := repo.DeleteFolder(t.Context(), docs.ID); err != nil {
		t.Fatal(err)
	}
	wantBack("deleted in Documentation")
	if n := f.node(other); n.DeletedAt == nil {
		t.Fatal("the other file should be in the trash with the folder")
	}

	// In the trash before this was so: the purge is the last chance.
	pgExec(t, f.db, `UPDATE files SET folder_id = $2, deleted_at = (SELECT deleted_at FROM file_folders WHERE id = $2) WHERE id = $1`, shot, docs.ID)
	objs, err := f.files.PurgeSubtree(t.Context(), f.node(docs.ID))
	if err != nil || len(objs) != 1 {
		t.Fatalf("purge = %v, %v; want only the other file", objs, err)
	}
	wantBack("purged")
}
