package filesvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	"github.com/Paca-AI/api/internal/platform/storage"
)

// fakeRepo is an in-memory filedom.Repository holding nodes by id.
type fakeRepo struct {
	nodes     map[uuid.UUID]*filedom.Node
	purged    []uuid.UUID
	trashed   []uuid.UUID
	moved     map[uuid.UUID]*uuid.UUID
	descends  bool
	touched   int
	starred   map[uuid.UUID]bool
	purgeObjs []filedom.StorageObject
	tasks     map[uuid.UUID]uuid.UUID // node -> the task whose folder it is, or is in
	tasksGone bool                    // those tasks are deleted
	tasksErr  error
	contents  []*filedom.Node // what a folder that is trashed or restored holds
	forced    bool
	moveErr   error
}

func newFakeRepo(nodes ...*filedom.Node) *fakeRepo {
	r := &fakeRepo{nodes: map[uuid.UUID]*filedom.Node{}, moved: map[uuid.UUID]*uuid.UUID{}, starred: map[uuid.UUID]bool{}, tasks: map[uuid.UUID]uuid.UUID{}}
	for _, n := range nodes {
		r.nodes[n.ID] = n
	}
	return r
}

func (r *fakeRepo) GetNode(_ context.Context, id, _ uuid.UUID) (*filedom.Node, error) {
	if n, ok := r.nodes[id]; ok {
		c := *n
		return &c, nil
	}
	return nil, filedom.ErrNodeNotFound
}
func (r *fakeRepo) List(context.Context, filedom.ListParams) ([]*filedom.Node, int, error) {
	return nil, 0, nil
}
func (r *fakeRepo) ListStarred(context.Context, filedom.Scope, uuid.UUID, int, int) ([]*filedom.Node, int, error) {
	return nil, 0, nil
}
func (r *fakeRepo) ListRecent(context.Context, filedom.Scope, uuid.UUID, int) ([]*filedom.Node, error) {
	return nil, nil
}
func (r *fakeRepo) ListTrash(context.Context, filedom.Scope, uuid.UUID, int, int) ([]*filedom.Node, int, error) {
	return nil, 0, nil
}
func (r *fakeRepo) Path(context.Context, uuid.UUID) ([]*filedom.Node, error) { return nil, nil }
func (r *fakeRepo) CreateFolder(_ context.Context, n *filedom.Node) error {
	r.nodes[n.ID] = n
	return nil
}
func (r *fakeRepo) Rename(_ context.Context, n *filedom.Node, name string) error {
	r.nodes[n.ID].Name = name
	return nil
}

// change is what a real write would report: n, or what the folder n holds.
func (r *fakeRepo) change(n *filedom.Node) filedom.AttachmentChange {
	c := filedom.AttachmentChange{Files: []*filedom.Node{n}}
	if n.IsFolder() {
		c.Files = r.contents
	}
	if task, ok := r.tasks[n.ID]; ok {
		c.Task = &task
	}
	return c
}
func (r *fakeRepo) Move(_ context.Context, n *filedom.Node, parent *uuid.UUID, name *string) error {
	if r.moveErr != nil {
		return r.moveErr
	}
	r.moved[n.ID] = parent
	if name != nil {
		r.nodes[n.ID].Name = *name
	}
	return nil
}
func (r *fakeRepo) IsSelfOrDescendant(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return r.descends, nil
}
func (r *fakeRepo) Trash(_ context.Context, n *filedom.Node, _ uuid.UUID, _ time.Time, force bool) (filedom.AttachmentChange, error) {
	r.trashed, r.forced = append(r.trashed, n.ID), force
	return r.change(n), nil
}
func (r *fakeRepo) Restore(_ context.Context, n *filedom.Node) (filedom.AttachmentChange, error) {
	return r.change(n), nil
}
func (r *fakeRepo) PurgeSubtree(_ context.Context, n *filedom.Node) ([]filedom.StorageObject, error) {
	r.purged = append(r.purged, n.ID)
	delete(r.tasks, n.ID)
	return r.purgeObjs, nil
}
func (r *fakeRepo) PurgeTrashedBefore(context.Context, time.Time, int) ([]filedom.StorageObject, error) {
	return r.purgeObjs, nil
}
func (r *fakeRepo) SetStarred(_ context.Context, _, item uuid.UUID, on bool) error {
	r.starred[item] = on
	return nil
}
func (r *fakeRepo) Relations(context.Context, uuid.UUID, uuid.UUID) (*filedom.Relations, error) {
	return &filedom.Relations{}, nil
}
func (r *fakeRepo) TaskFolder(_ context.Context, _, node uuid.UUID) (*filedom.TaskFolder, error) {
	if r.tasksErr != nil {
		return nil, r.tasksErr
	}
	if task, ok := r.tasks[node]; ok {
		return &filedom.TaskFolder{TaskID: task, Live: !r.tasksGone}, nil
	}
	return nil, nil
}
func (r *fakeRepo) TaskFolders(context.Context, uuid.UUID, uuid.UUID) (*filedom.TaskFolders, error) {
	return &filedom.TaskFolders{}, nil
}
func (r *fakeRepo) EnsureTaskFolder(_ context.Context, p, task uuid.UUID) (uuid.UUID, error) {
	root := folder("PACA-9", filedom.SystemKeyTask, &p)
	r.nodes[root.ID], r.tasks[root.ID] = root, task
	return root.ID, nil
}
func (r *fakeRepo) Touch(context.Context, uuid.UUID, uuid.UUID) error { r.touched++; return nil }

type fakeFiles struct {
	files map[uuid.UUID]*attachmentdom.File
}

func (f *fakeFiles) CreateFile(_ context.Context, file *attachmentdom.File) error {
	f.files[file.ID] = file
	return nil
}
func (f *fakeFiles) FindFileByID(_ context.Context, id uuid.UUID) (*attachmentdom.File, error) {
	if file, ok := f.files[id]; ok {
		return file, nil
	}
	return nil, attachmentdom.ErrFileNotFound
}
func (f *fakeFiles) UpdateFileStatus(_ context.Context, id uuid.UUID, st attachmentdom.UploadStatus, mp *string) error {
	f.files[id].UploadStatus = st
	f.files[id].MultipartUploadID = mp
	return nil
}
func (f *fakeFiles) DeleteFile(_ context.Context, id uuid.UUID) error {
	delete(f.files, id)
	return nil
}

type fakeStore struct {
	deleted  []string
	got      string
	statSize int64
	statErr  error
}

func (s *fakeStore) PresignPutObject(_ context.Context, _, key, _ string, _ time.Duration) (string, error) {
	return "put://" + key, nil
}
func (s *fakeStore) PresignGetObject(_ context.Context, _, key string, _ time.Duration, disp string) (string, error) {
	s.got = disp
	return "get://" + key, nil
}
func (s *fakeStore) InitiateMultipartUpload(_ context.Context, _, _, _ string, _ int64, _ int64, _ time.Duration) (*storage.MultipartUpload, error) {
	return &storage.MultipartUpload{UploadID: "u1"}, nil
}
func (s *fakeStore) CompleteMultipartUpload(context.Context, string, string, string, []storage.CompletedPart) error {
	return nil
}
func (s *fakeStore) AbortMultipartUpload(context.Context, string, string, string) error { return nil }
func (s *fakeStore) DeleteObject(_ context.Context, _, key string) error {
	s.deleted = append(s.deleted, key)
	return nil
}
func (s *fakeStore) EnsureBucket(context.Context, string) error { return nil }
func (s *fakeStore) GetObject(context.Context, string, string, int64) ([]byte, error) {
	return nil, nil
}
func (s *fakeStore) PutObject(context.Context, string, string, string, []byte) error { return nil }

var (
	project = uuid.New()
	other   = uuid.New()
	actor   = uuid.New()
)

func folder(name, system string, p *uuid.UUID) *filedom.Node {
	return &filedom.Node{ID: uuid.New(), ProjectID: p, Kind: filedom.KindFolder, Name: name, SystemKey: system}
}

func fileNode(name, source string, parent *filedom.Node) *filedom.Node {
	n := &filedom.Node{ID: uuid.New(), ProjectID: &project, Kind: filedom.KindFile, Name: name, Source: source, StorageKey: "k/" + name, Bucket: "b"}
	if parent != nil {
		n.ParentID = &parent.ID
		n.ParentSystemKey = parent.SystemKey
	}
	return n
}

func newSvc(repo *fakeRepo) (*Service, *fakeFiles, *fakeStore) {
	files := &fakeFiles{files: map[uuid.UUID]*attachmentdom.File{}}
	store := &fakeStore{}
	return New(repo, files, store, "b"), files, store
}

var scope = filedom.Scope{ProjectID: &project}

func TestNodesOfAnotherScopeAreNotFound(t *testing.T) {
	foreign := folder("X", "", &other)
	svc, _, _ := newSvc(newFakeRepo(foreign))
	if _, err := svc.Get(t.Context(), scope, actor, foreign.ID); !errors.Is(err, filedom.ErrNodeNotFound) {
		t.Fatalf("Get across projects = %v, want not found", err)
	}
	if err := svc.Trash(t.Context(), scope, actor, foreign.ID, false); !errors.Is(err, filedom.ErrNodeNotFound) {
		t.Fatalf("Trash across projects = %v, want not found", err)
	}
	general := filedom.Scope{}
	if _, err := svc.Get(t.Context(), general, actor, foreign.ID); !errors.Is(err, filedom.ErrNodeNotFound) {
		t.Fatalf("a project folder must not be reachable from the general scope, got %v", err)
	}
}

func TestDefaultFoldersAreLocked(t *testing.T) {
	sys := folder("Task attachments", filedom.SystemKeyTaskRoot, &project)
	inSys := fileNode("img.png", filedom.SourceDoc, sys)
	repo := newFakeRepo(sys, inSys)
	svc, _, _ := newSvc(repo)

	if _, err := svc.Rename(t.Context(), scope, actor, sys.ID, "x"); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("rename default folder = %v", err)
	}
	if err := svc.Trash(t.Context(), scope, actor, sys.ID, false); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("trash default folder = %v", err)
	}
	if _, err := svc.Rename(t.Context(), scope, actor, inSys.ID, "x"); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("rename file inside default folder = %v", err)
	}
	if _, err := svc.Move(t.Context(), scope, actor, inSys.ID, nil); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("move file out of default folder = %v", err)
	}
	if _, err := svc.CreateFolder(t.Context(), scope, actor, &sys.ID, "sub"); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("create folder inside default folder = %v", err)
	}
	if _, err := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{ParentID: &sys.ID, FileName: "a.txt", FileSize: 1}); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Fatalf("upload into default folder = %v", err)
	}
}

// A file that something else references is deleted for good, never parked in
// the trash where it would later detach from its owner without a word.
func TestReferencedFilesAreDeletedForGood(t *testing.T) {
	for _, source := range []string{filedom.SourceDoc, filedom.SourceAnnotation} {
		sys := folder("Default", filedom.SystemKeyDocs, &project)
		f := fileNode("shot.png", source, sys)
		repo := newFakeRepo(sys, f)
		repo.purgeObjs = []filedom.StorageObject{{Bucket: "b", Key: "k/shot.png"}}
		svc, _, store := newSvc(repo)

		if err := svc.Trash(t.Context(), scope, actor, f.ID, false); err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if len(repo.trashed) != 0 || len(repo.purged) != 1 || len(store.deleted) != 1 {
			t.Fatalf("%s: trashed %v purged %v deleted %v, want purged and removed from the store", source, repo.trashed, repo.purged, store.deleted)
		}
	}

	// A plain upload still goes to the trash.
	up := fileNode("plain.txt", filedom.SourceUpload, nil)
	repo := newFakeRepo(up)
	svc, _, _ := newSvc(repo)
	if err := svc.Trash(t.Context(), scope, actor, up.ID, false); err != nil || len(repo.trashed) != 1 || len(repo.purged) != 0 {
		t.Fatalf("trash upload = %v, trashed %v purged %v", err, repo.trashed, repo.purged)
	}
}

func TestTrashingATaskAttachmentCanBeUndone(t *testing.T) {
	taskFolder := folder("PACA-1", filedom.SystemKeyTask, &project)
	att := fileNode("spec.pdf", filedom.SourceTaskAttachment, taskFolder)
	repo := newFakeRepo(taskFolder, att)
	svc, _, store := newSvc(repo)

	if err := svc.Trash(t.Context(), scope, actor, att.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.trashed) != 1 || len(repo.purged) != 0 || len(store.deleted) != 0 {
		t.Fatalf("trashed %v purged %v deleted %v, want it in the trash", repo.trashed, repo.purged, store.deleted)
	}
}

// A task's folder is locked, what is inside is not. It takes new content for as
// long as the task exists.
func TestATasksFolderIsOpen(t *testing.T) {
	taskFolder := folder("PACA-1", filedom.SystemKeyTask, &project)
	sub := folder("Designs", "", &project)
	sub.ParentID, sub.ParentSystemKey = &taskFolder.ID, taskFolder.SystemKey
	att := fileNode("spec.pdf", filedom.SourceTaskAttachment, taskFolder)
	repo := newFakeRepo(taskFolder, sub, att)
	repo.tasks[taskFolder.ID], repo.tasks[sub.ID] = uuid.New(), uuid.New()
	svc, _, _ := newSvc(repo)
	into := func(dst uuid.UUID) map[string]error {
		_, folderErr := svc.CreateFolder(t.Context(), scope, actor, &dst, "New")
		_, uploadErr := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{ParentID: &dst, FileName: "a.txt", FileSize: 1})
		_, moveErr := svc.Move(t.Context(), scope, actor, att.ID, &dst)
		_, updateErr := svc.Update(t.Context(), scope, actor, att.ID, nil, true, &dst)
		return map[string]error{"create a folder in": folderErr, "upload into": uploadErr, "move into": moveErr, "update into": updateErr}
	}

	if _, err := svc.Rename(t.Context(), scope, actor, taskFolder.ID, "x"); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Errorf("rename the task's folder = %v, want ErrNodeLocked", err)
	}
	if _, err := svc.Move(t.Context(), scope, actor, taskFolder.ID, nil); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Errorf("move the task's folder = %v, want ErrNodeLocked", err)
	}
	if err := svc.Trash(t.Context(), scope, actor, taskFolder.ID, true); !errors.Is(err, filedom.ErrNodeLocked) {
		t.Errorf("force delete the task's folder = %v, want ErrNodeLocked", err)
	}
	for _, id := range []uuid.UUID{att.ID, sub.ID} {
		if _, err := svc.Rename(t.Context(), scope, actor, id, "renamed"); err != nil {
			t.Errorf("rename: %v", err)
		}
	}
	for _, dst := range []uuid.UUID{taskFolder.ID, sub.ID} {
		for what, err := range into(dst) {
			if err != nil {
				t.Errorf("%s: %v", what, err)
			}
		}
	}
	repo.tasksGone = true
	for _, dst := range []uuid.UUID{taskFolder.ID, sub.ID} {
		for what, err := range into(dst) {
			if !errors.Is(err, filedom.ErrNodeLocked) {
				t.Errorf("%s a deleted task's folder = %v, want ErrNodeLocked", what, err)
			}
		}
	}
	if err := svc.Trash(t.Context(), scope, actor, sub.ID, true); err != nil || !repo.forced {
		t.Errorf("force delete a subfolder = %v, forced %v", err, repo.forced)
	}
}

func TestMoveRules(t *testing.T) {
	a, b := folder("A", "", &project), folder("B", "", &project)
	f := fileNode("f.txt", filedom.SourceUpload, nil)
	repo := newFakeRepo(a, b, f)
	svc, _, _ := newSvc(repo)

	repo.descends = true
	if _, err := svc.Move(t.Context(), scope, actor, a.ID, &b.ID); !errors.Is(err, filedom.ErrMoveIntoSelf) {
		t.Fatalf("moving a folder into its descendant = %v", err)
	}
	// A file has no descendants, so the cycle check does not apply to it.
	if _, err := svc.Move(t.Context(), scope, actor, f.ID, &b.ID); err != nil {
		t.Fatalf("move file = %v", err)
	}
	if _, err := svc.Move(t.Context(), scope, actor, f.ID, &f.ID); !errors.Is(err, filedom.ErrNotFolder) {
		t.Fatalf("moving into a file = %v, want not-a-folder", err)
	}
}

// A refused move must not leave the new name behind.
func TestUpdateRenamesAndMovesInOneStep(t *testing.T) {
	f, dst := fileNode("a.txt", filedom.SourceUpload, nil), folder("Specs", "", &project)
	repo := newFakeRepo(f, dst)
	svc, _, _ := newSvc(repo)
	name := "b.txt"

	repo.moveErr = filedom.ErrMoveAcrossTask
	if _, err := svc.Update(t.Context(), scope, actor, f.ID, &name, true, &dst.ID); !errors.Is(err, filedom.ErrMoveAcrossTask) {
		t.Fatalf("refused move = %v, want ErrMoveAcrossTask", err)
	}
	if got := repo.nodes[f.ID].Name; got != "a.txt" {
		t.Fatalf("name after a refused move = %q, want it unchanged", got)
	}
	repo.moveErr = nil
	if n, err := svc.Update(t.Context(), scope, actor, f.ID, &name, true, &dst.ID); err != nil || n.Name != name || repo.moved[f.ID] != &dst.ID {
		t.Fatalf("update = %+v, %v, moved to %v", n, err, repo.moved[f.ID])
	}
}

// The task's own route makes folders in that task only, and tells open clients as
// Files does.
func TestCreateTaskFolder(t *testing.T) {
	task := uuid.New()
	mine, sub := folder("PACA-1", filedom.SystemKeyTask, &project), folder("Designs", "", &project)
	theirs, plain, trashed := folder("PACA-2", filedom.SystemKeyTask, &project), folder("Specs", "", &project), folder("Old", "", &project)
	file := fileNode("a.txt", filedom.SourceTaskAttachment, mine)
	now := time.Now()
	trashed.DeletedAt = &now
	repo := newFakeRepo(mine, sub, theirs, plain, trashed, file)
	repo.tasks = map[uuid.UUID]uuid.UUID{mine.ID: task, sub.ID: task, trashed.ID: task, file.ID: task, theirs.ID: uuid.New()}
	svc, _, _ := newSvc(repo)
	sink := &recordingSink{}
	svc.WithRealtime(sink)

	for what, parent := range map[string]uuid.UUID{"another task's folder": theirs.ID, "a project folder": plain.ID,
		"a trashed folder": trashed.ID, "a file": file.ID, "an unknown folder": uuid.New()} {
		if _, err := svc.CreateTaskFolder(t.Context(), project, task, actor, &parent, "New"); !errors.Is(err, attachmentdom.ErrFolderNotInTask) {
			t.Errorf("in %s = %v, want ErrFolderNotInTask", what, err)
		}
	}
	before := len(repo.nodes)
	if _, err := svc.CreateTaskFolder(t.Context(), project, task, actor, nil, "a/b"); !errors.Is(err, filedom.ErrNameInvalid) || len(repo.nodes) != before {
		t.Errorf("bad name = %v with %d new folders, want ErrNameInvalid and none", err, len(repo.nodes)-before)
	}
	if len(sink.msgs) != 0 {
		t.Fatalf("announced %+v for folders that were not made", sink.msgs)
	}

	n, err := svc.CreateTaskFolder(t.Context(), project, task, actor, &sub.ID, "  Drafts ")
	if err != nil || n.Name != "Drafts" || *n.ParentID != sub.ID {
		t.Fatalf("in a subfolder = %+v, %v", n, err)
	}
	if len(sink.msgs) != 1 || sink.msgs[0].Payload["change"] != changeCreated || folderIDs(t, sink.msgs[0])[0] != sub.ID.String() {
		t.Fatalf("announced %+v, want one folder made in %s", sink.msgs, sub.ID)
	}
	if n, err = svc.CreateTaskFolder(t.Context(), project, task, actor, nil, "Top"); err != nil || repo.nodes[*n.ParentID].SystemKey != filedom.SystemKeyTask {
		t.Fatalf("without a parent = %+v, %v; want it in the task's own folder", n, err)
	}

	repo.tasksGone = true
	if _, err := svc.CreateTaskFolder(t.Context(), project, task, actor, &sub.ID, "New"); !errors.Is(err, attachmentdom.ErrTaskNotInProject) {
		t.Errorf("on a deleted task = %v, want ErrTaskNotInProject", err)
	}
}

func TestNameValidation(t *testing.T) {
	svc, _, _ := newSvc(newFakeRepo())
	for _, name := range []string{"", "  ", ".", "..", "a/b", `a\b`, "bad\nname"} {
		if _, err := svc.CreateFolder(t.Context(), scope, actor, nil, name); !errors.Is(err, filedom.ErrNameInvalid) {
			t.Errorf("CreateFolder(%q) = %v, want invalid name", name, err)
		}
	}
	n, err := svc.CreateFolder(t.Context(), scope, actor, nil, "  Reports  ")
	if err != nil || n.Name != "Reports" {
		t.Fatalf("CreateFolder trims the name: %+v, %v", n, err)
	}
}

func TestUploadFlow(t *testing.T) {
	svc, files, _ := newSvc(newFakeRepo())
	repoNode := fileNode("a.txt", filedom.SourceUpload, nil)
	_ = repoNode

	session, err := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{FileName: "a.txt", ContentType: "text/plain", FileSize: 10})
	if err != nil || session.UploadURL == "" || session.IsMultipart {
		t.Fatalf("small upload = %+v, %v", session, err)
	}
	f := files.files[session.FileID]
	if f.ProjectID == nil || *f.ProjectID != project || f.UploadStatus != attachmentdom.UploadStatusPending {
		t.Fatalf("pending file = %+v, want project scope and pending", f)
	}

	big, err := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{FileName: "b.bin", FileSize: storage.MultipartThreshold})
	if err != nil || !big.IsMultipart || big.Multipart.UploadID != "u1" {
		t.Fatalf("multipart upload = %+v, %v", big, err)
	}
	if _, err := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{FileName: "c", FileSize: filedom.MaxFileSize + 1}); !errors.Is(err, filedom.ErrFileTooLarge) {
		t.Fatalf("oversize upload = %v", err)
	}
	if _, err := svc.InitiateUpload(t.Context(), scope, actor, filedom.UploadInput{FileName: "c", FileSize: 0}); !errors.Is(err, attachmentdom.ErrFileSizeZero) {
		t.Fatalf("empty upload = %v", err)
	}

	// Another user, or another scope, cannot complete the upload.
	if _, err := svc.CompleteUpload(t.Context(), scope, uuid.New(), filedom.CompleteInput{FileID: session.FileID}); !errors.Is(err, filedom.ErrUploadScopeMismatch) {
		t.Fatalf("complete as another user = %v", err)
	}
	if _, err := svc.CompleteUpload(t.Context(), filedom.Scope{}, actor, filedom.CompleteInput{FileID: session.FileID}); !errors.Is(err, filedom.ErrUploadScopeMismatch) {
		t.Fatalf("complete from the general scope = %v", err)
	}
}

func TestDownloadRules(t *testing.T) {
	f := fileNode("my file.txt", filedom.SourceUpload, nil)
	d := folder("D", "", &project)
	gone := fileNode("old.txt", filedom.SourceUpload, nil)
	now := time.Now()
	gone.DeletedAt = &now
	repo := newFakeRepo(f, d, gone)
	svc, _, store := newSvc(repo)

	url, _, err := svc.DownloadURL(t.Context(), scope, actor, f.ID, time.Minute, true)
	if err != nil || url != "get://k/my file.txt" || store.got == "" || repo.touched != 1 {
		t.Fatalf("download = %q, %v, disposition %q, touched %d", url, err, store.got, repo.touched)
	}
	if _, _, err := svc.DownloadURL(t.Context(), scope, actor, d.ID, time.Minute, false); !errors.Is(err, filedom.ErrNotFile) {
		t.Fatalf("download a folder = %v", err)
	}
	if _, _, err := svc.DownloadURL(t.Context(), scope, actor, gone.ID, time.Minute, false); !errors.Is(err, filedom.ErrNodeTrashed) {
		t.Fatalf("download a trashed file = %v", err)
	}
}

func TestRestoreAndPermanentDeleteNeedTheTrash(t *testing.T) {
	live := fileNode("a.txt", filedom.SourceUpload, nil)
	svc, _, _ := newSvc(newFakeRepo(live))
	if _, err := svc.Restore(t.Context(), scope, actor, live.ID); !errors.Is(err, filedom.ErrNodeNotTrashed) {
		t.Fatalf("restore a live file = %v", err)
	}
	if err := svc.DeletePermanently(t.Context(), scope, live.ID); !errors.Is(err, filedom.ErrNodeNotTrashed) {
		t.Fatalf("permanently delete a live file = %v", err)
	}
}

func (s *fakeStore) StatObject(context.Context, string, string) (int64, error) {
	return s.statSize, s.statErr
}

func TestCompleteUploadRequiresTheObject(t *testing.T) {
	repo := newFakeRepo()
	svc, files, store := newSvc(repo)
	id := uuid.New()
	files.files[id] = &attachmentdom.File{
		ID: id, StorageKey: "files/" + project.String() + "/" + id.String() + "/a.txt", Bucket: "b",
		FileSize: 10, UploadStatus: attachmentdom.UploadStatusPending, UploadedBy: &actor, ProjectID: &project,
	}
	repo.nodes[id] = &filedom.Node{ID: id, ProjectID: &project, Kind: filedom.KindFile, Name: "a.txt"}

	store.statErr = errors.New("not found")
	if _, err := svc.CompleteUpload(t.Context(), scope, actor, filedom.CompleteInput{FileID: id}); !errors.Is(err, filedom.ErrUploadNotComplete) {
		t.Fatalf("missing object: err = %v, want ErrUploadNotComplete", err)
	}
	store.statErr, store.statSize = nil, 3
	if _, err := svc.CompleteUpload(t.Context(), scope, actor, filedom.CompleteInput{FileID: id}); !errors.Is(err, filedom.ErrUploadNotComplete) {
		t.Fatalf("size mismatch: err = %v, want ErrUploadNotComplete", err)
	}
	if files.files[id].UploadStatus != attachmentdom.UploadStatusPending {
		t.Fatal("a rejected upload must stay pending")
	}
	store.statSize = 10
	if _, err := svc.CompleteUpload(t.Context(), scope, actor, filedom.CompleteInput{FileID: id}); err != nil {
		t.Fatalf("matching object: %v", err)
	}
}

func TestActiveContentIsForcedToDownload(t *testing.T) {
	for _, c := range []struct{ ct, name string }{
		{"text/html", "a.bin"},
		{"text/html;", "a.bin"},
		{"image/svg+xml; charset=utf-8", "a"},
		{"image/svg+xml; charset=utf-8;", "diagram.png"},
		{"image/svg+xml; invalid", "diagram.png"},
		{"text/html; bad", "report.png"},
		{`text/html; charset="unterminated`, "report.png"},
		{"application/octet-stream", "x.HTML"},
	} {
		if !isActiveContent(c.ct, c.name) {
			t.Errorf("%v should be active content", c)
		}
	}
	if isActiveContent("image/png", "a.png") || isActiveContent("application/pdf", "a.pdf") {
		t.Error("images and PDFs must stay inline")
	}
}
