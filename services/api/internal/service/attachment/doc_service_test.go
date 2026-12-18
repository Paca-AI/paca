package attachmentsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
)

// fakeDocRepoForChecker is a minimal docdom.DocumentRepository backing
// NewDocOwnerChecker in tests. Only FindDocumentByID is exercised by the
// checker; the remaining methods are unused stubs.
type fakeDocRepoForChecker struct {
	docs map[uuid.UUID]*docdom.Document
}

func (r *fakeDocRepoForChecker) ListDocuments(context.Context, uuid.UUID, docdom.DocumentFilter, *string, int) ([]*docdom.Document, bool, error) {
	return nil, false, nil
}

func (r *fakeDocRepoForChecker) ListAllDocuments(context.Context, uuid.UUID) ([]*docdom.Document, error) {
	return nil, nil
}
func (r *fakeDocRepoForChecker) SearchDocuments(context.Context, uuid.UUID, string, int) ([]*docdom.Document, error) {
	return nil, nil
}
func (r *fakeDocRepoForChecker) FindDocumentByID(_ context.Context, id uuid.UUID) (*docdom.Document, error) {
	d, ok := r.docs[id]
	if !ok {
		return nil, docdom.ErrDocNotFound
	}
	return d, nil
}
func (r *fakeDocRepoForChecker) CreateDocument(context.Context, *docdom.Document) error { return nil }
func (r *fakeDocRepoForChecker) UpdateDocument(context.Context, *docdom.Document) error { return nil }
func (r *fakeDocRepoForChecker) UpdateDocumentAtomic(context.Context, uuid.UUID, func(*docdom.Document) error) (*docdom.Document, error) {
	return nil, nil
}
func (r *fakeDocRepoForChecker) DeleteDocument(context.Context, uuid.UUID) error { return nil }

var _ docdom.DocumentRepository = (*fakeDocRepoForChecker)(nil)

// ---------------------------------------------------------------------------
// docOwnerChecker (GHSA-xwmv-9c7h-g947 / PACA-003)
// ---------------------------------------------------------------------------

func TestDocOwnerChecker_DocBelongsToProject(t *testing.T) {
	projectID := uuid.New()
	docID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		docID: {ID: docID, ProjectID: projectID},
	}}
	checker := NewDocOwnerChecker(docRepo)

	if err := checker.DocBelongsToProject(context.Background(), projectID, docID); err != nil {
		t.Fatalf("expected nil for matching project, got %v", err)
	}

	if err := checker.DocBelongsToProject(context.Background(), uuid.New(), docID); !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for mismatched project, got %v", err)
	}

	if err := checker.DocBelongsToProject(context.Background(), projectID, uuid.New()); !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for a nonexistent document, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Service.GetDocFileDownloadURL / Service.DeleteDocFile
// ---------------------------------------------------------------------------

// newDocFileTestService wires a Service around a doc file whose storage key
// is scoped under docID, plus a real docOwnerChecker backed by docRepo — so
// tests exercise the full project-scoping chain end to end, not just the
// pre-existing storage-key-prefix check.
func newDocFileTestService(docRepo *fakeDocRepoForChecker) (svc *Service, fileID, docID uuid.UUID) {
	docID = uuid.New()
	fileID = uuid.New()
	repo := &fakeRepo{
		files: map[uuid.UUID]*attachmentdom.File{
			fileID: {
				ID:          fileID,
				StorageKey:  "docs/" + docID.String() + "/" + fileID.String() + "/file.txt",
				Bucket:      "test-bucket",
				FileName:    "file.txt",
				ContentType: "text/plain",
				FileSize:    5,
			},
		},
		attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{},
	}
	store := &fakeStore{objectBytes: []byte("hello")}
	svc = New(repo, fakeTaskChecker{}, NewDocOwnerChecker(docRepo), store, "test-bucket")
	return svc, fileID, docID
}

func TestGetDocFileDownloadURL_WrongProject_ReturnsNotFound(t *testing.T) {
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{}}
	svc, fileID, docID := newDocFileTestService(docRepo)
	docRepo.docs[docID] = &docdom.Document{ID: docID, ProjectID: ownerProjectID}

	_, err := svc.GetDocFileDownloadURL(context.Background(), attackerProjectID, docID, fileID, 15*time.Minute)
	if !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for cross-project download, got %v", err)
	}
}

func TestGetDocFileDownloadURL_OwnProject_PassesOwnershipCheck(t *testing.T) {
	ownerProjectID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{}}
	svc, fileID, docID := newDocFileTestService(docRepo)
	docRepo.docs[docID] = &docdom.Document{ID: docID, ProjectID: ownerProjectID}

	// fakeStore.PresignGetObject is an unimplemented stub, so this can't
	// return a real URL — the point is that the request gets past the
	// project-ownership gate instead of being rejected by it.
	_, err := svc.GetDocFileDownloadURL(context.Background(), ownerProjectID, docID, fileID, 15*time.Minute)
	if errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("same-project download must not be rejected by the ownership check, got %v", err)
	}
}

func TestDeleteDocFile_WrongProject_ReturnsNotFound(t *testing.T) {
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{}}
	svc, fileID, docID := newDocFileTestService(docRepo)
	docRepo.docs[docID] = &docdom.Document{ID: docID, ProjectID: ownerProjectID}

	err := svc.DeleteDocFile(context.Background(), attackerProjectID, docID, fileID)
	if !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for cross-project delete, got %v", err)
	}

	if _, findErr := svc.repo.FindFileByID(context.Background(), fileID); findErr != nil {
		t.Errorf("file must not be deleted by a rejected cross-project request: %v", findErr)
	}
}

func TestDeleteDocFile_OwnProject_PassesOwnershipCheck(t *testing.T) {
	ownerProjectID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{}}
	svc, fileID, docID := newDocFileTestService(docRepo)
	docRepo.docs[docID] = &docdom.Document{ID: docID, ProjectID: ownerProjectID}

	// fakeStore.DeleteObject is an unimplemented stub, so this can't
	// actually succeed — the point is that the request gets past the
	// project-ownership gate instead of being rejected by it.
	err := svc.DeleteDocFile(context.Background(), ownerProjectID, docID, fileID)
	if errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("same-project delete must not be rejected by the ownership check, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Service.InitiateDocUpload / Service.CompleteDocUpload (GHSA-mx24-j477-c5cm)
// ---------------------------------------------------------------------------

// newDocUploadTestService wires a Service around an empty file repo, plus a
// real docOwnerChecker backed by docRepo, for exercising the
// InitiateDocUpload/CompleteDocUpload project-ownership gate end to end.
func newDocUploadTestService(docRepo *fakeDocRepoForChecker) (svc *Service, repo *fakeRepo) {
	repo = &fakeRepo{
		files:       map[uuid.UUID]*attachmentdom.File{},
		attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{},
	}
	store := &fakeStore{}
	svc = New(repo, fakeTaskChecker{}, NewDocOwnerChecker(docRepo), store, "test-bucket")
	return svc, repo
}

func TestInitiateDocUpload_WrongProject_ReturnsNotFound(t *testing.T) {
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	docID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		docID: {ID: docID, ProjectID: ownerProjectID},
	}}
	svc, repo := newDocUploadTestService(docRepo)

	_, err := svc.InitiateDocUpload(context.Background(), attackerProjectID, attachmentdom.DocUploadInput{
		DocID:       docID,
		FileName:    "file.txt",
		ContentType: "text/plain",
		FileSize:    5,
		UploadedBy:  uuid.New(),
	})
	if !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for cross-project upload, got %v", err)
	}
	if len(repo.files) != 0 {
		t.Errorf("file must not be created by a rejected cross-project request, got %d file(s)", len(repo.files))
	}
}

func TestInitiateDocUpload_OwnProject_PassesOwnershipCheck(t *testing.T) {
	ownerProjectID := uuid.New()
	docID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		docID: {ID: docID, ProjectID: ownerProjectID},
	}}
	svc, _ := newDocUploadTestService(docRepo)

	// fakeStore.PresignPutObject is an unimplemented stub, so this can't
	// return a real session — the point is that the request gets past the
	// project-ownership gate instead of being rejected by it.
	_, err := svc.InitiateDocUpload(context.Background(), ownerProjectID, attachmentdom.DocUploadInput{
		DocID:       docID,
		FileName:    "file.txt",
		ContentType: "text/plain",
		FileSize:    5,
		UploadedBy:  uuid.New(),
	})
	if errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("same-project upload must not be rejected by the ownership check, got %v", err)
	}
}

func TestCompleteDocUpload_WrongProject_ReturnsNotFound(t *testing.T) {
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	docID := uuid.New()
	fileID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		docID: {ID: docID, ProjectID: ownerProjectID},
	}}
	svc, repo := newDocUploadTestService(docRepo)
	repo.files[fileID] = &attachmentdom.File{
		ID:           fileID,
		StorageKey:   "docs/" + docID.String() + "/" + fileID.String() + "/file.txt",
		Bucket:       "test-bucket",
		FileName:     "file.txt",
		ContentType:  "text/plain",
		FileSize:     5,
		UploadStatus: attachmentdom.UploadStatusPending,
	}

	_, err := svc.CompleteDocUpload(context.Background(), attackerProjectID, attachmentdom.DocCompleteUploadInput{
		FileID: fileID,
		DocID:  docID,
	})
	if !errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("expected ErrDocNotInProject for cross-project complete-upload, got %v", err)
	}
	if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusPending {
		t.Errorf("file status must not change on a rejected cross-project request, got %v", repo.files[fileID].UploadStatus)
	}
}

func TestCompleteDocUpload_OwnProject_PassesOwnershipCheck(t *testing.T) {
	ownerProjectID := uuid.New()
	docID := uuid.New()
	fileID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		docID: {ID: docID, ProjectID: ownerProjectID},
	}}
	svc, repo := newDocUploadTestService(docRepo)
	repo.files[fileID] = &attachmentdom.File{
		ID:           fileID,
		StorageKey:   "docs/" + docID.String() + "/" + fileID.String() + "/file.txt",
		Bucket:       "test-bucket",
		FileName:     "file.txt",
		ContentType:  "text/plain",
		FileSize:     5,
		UploadStatus: attachmentdom.UploadStatusPending,
	}

	_, err := svc.CompleteDocUpload(context.Background(), ownerProjectID, attachmentdom.DocCompleteUploadInput{
		FileID: fileID,
		DocID:  docID,
	})
	if errors.Is(err, attachmentdom.ErrDocNotInProject) {
		t.Fatalf("same-project complete-upload must not be rejected by the ownership check, got %v", err)
	}
}

func TestCompleteDocUpload_RejectsFileFromOtherOwner(t *testing.T) {
	projectID := uuid.New()
	attackerDocID := uuid.New()
	victimDocID := uuid.New()
	victimTaskID := uuid.New()
	docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{
		attackerDocID: {ID: attackerDocID, ProjectID: projectID},
	}}

	cases := []struct {
		name       string
		storageKey string
	}{
		{"another doc file", "docs/" + victimDocID.String() + "/" + uuid.New().String() + "/secret.txt"},
		{"task file", "tasks/" + victimTaskID.String() + "/" + uuid.New().String() + "/secret.txt"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo := newDocUploadTestService(docRepo)
			fileID := uuid.New()
			repo.files[fileID] = &attachmentdom.File{
				ID:           fileID,
				StorageKey:   tc.storageKey,
				Bucket:       "test-bucket",
				FileName:     "secret.txt",
				ContentType:  "text/plain",
				FileSize:     10,
				UploadStatus: attachmentdom.UploadStatusPending,
			}

			_, err := svc.CompleteDocUpload(context.Background(), projectID, attachmentdom.DocCompleteUploadInput{
				FileID: fileID,
				DocID:  attackerDocID,
			})
			if !errors.Is(err, attachmentdom.ErrDocFileMismatch) {
				t.Fatalf("got err %v, want ErrDocFileMismatch", err)
			}
			if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusPending {
				t.Fatalf("file status mutated to %v", repo.files[fileID].UploadStatus)
			}
		})
	}
}
