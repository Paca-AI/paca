package docsvc_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	docsvc "github.com/Paca-AI/api/internal/service/doc"
)

// seedLocked stores a managed copy of repository "paca", locked.
func seedLocked(t *testing.T, repo *fakeDocRepo, projectID uuid.UUID) *docdom.Document {
	t.Helper()
	d := seedDoc(repo, projectID, hashBlocksA, true)
	stored, _ := repo.FindDocumentByID(context.Background(), d.ID)
	stored.Source = &docdom.DocSource{Repository: "paca", Path: "docs/plan.md", Commit: "abc"}
	stored.SourceLocked = true
	_ = repo.CreateDocument(context.Background(), stored)
	return stored
}

func TestUpdateDocument_LockedRejectsPlainWrite(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)

	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB)}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("content write: err = %v, want ErrDocLocked", err)
	}
	title := "Renamed"
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Title: &title}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("title write: err = %v, want ErrDocLocked", err)
	}
	stored, _ := repo.FindDocumentByID(ctx, d.ID)
	if string(stored.Content) != hashBlocksA || stored.Title != d.Title {
		t.Fatalf("locked doc was changed: %+v", stored)
	}
	// Saving the content it already has (the web editor's autosave) is a
	// no-op, not a refusal.
	if _, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksANewIDs)}); err != nil || change.Any() {
		t.Fatalf("same-content write: change %+v err %v", change, err)
	}
}

func TestUpdateDocument_LockedAllowsSameRepositorySource(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)
	// The push comes from the locker: naming the repository alone is not
	// enough (see document_lock_permission_test.go).
	locker := uuid.New()
	d.LockedBy = &locker
	_ = repo.CreateDocument(ctx, d)

	src := &docdom.DocSource{Repository: "paca", Path: "docs/plan.md", Commit: "def"}
	got, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src, UpdatedBy: &locker})
	if err != nil || !change.Content || !change.Source {
		t.Fatalf("change %+v err %v", change, err)
	}
	if !got.SourceLocked || !docdom.SameSource(got.Source, src) {
		t.Fatalf("got %+v", got)
	}
}

func TestUpdateDocument_LockedRejectsOtherRepository(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)

	src := &docdom.DocSource{Repository: "other", Path: "docs/plan.md"}
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("err = %v, want ErrDocLocked", err)
	}
	stored, _ := repo.FindDocumentByID(ctx, d.ID)
	if stored.Source.Repository != "paca" || string(stored.Content) != hashBlocksA {
		t.Fatalf("stored = %+v", stored)
	}
}

func TestUpdateDocument_LockedRejectsForeignSourceWithoutContentChange(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)

	foreignSrc := &docdom.DocSource{Repository: "other", Path: "docs/plan.md", Commit: "xyz"}

	// Same content + foreign source must not hijack Source.Repository.
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{
		Content: raw(hashBlocksA),
		Source:  foreignSrc,
	}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("same-content foreign source: err = %v, want ErrDocLocked", err)
	}

	// Nil content + foreign source must not hijack Source.Repository.
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{
		Source: foreignSrc,
	}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("nil-content foreign source: err = %v, want ErrDocLocked", err)
	}

	// Unlock + foreign source in a single write must also be rejected.
	unlock := false
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{
		Lock:   &unlock,
		Source: foreignSrc,
	}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("unlock with foreign source: err = %v, want ErrDocLocked", err)
	}

	stored, _ := repo.FindDocumentByID(ctx, d.ID)
	if stored.Source.Repository != "paca" || !stored.SourceLocked {
		t.Fatalf("stored = %+v, want locked to paca", stored)
	}

	// Same-repository commit-only source update remains allowed.
	sameRepoSrc := &docdom.DocSource{Repository: "paca", Path: "docs/plan.md", Commit: "def"}
	got, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Source: sameRepoSrc})
	if err != nil || !change.Source || got.Source.Commit != "def" {
		t.Fatalf("same-repo source update failed: got=%+v change=%+v err=%v", got, change, err)
	}
}

func TestUpdateDocument_LockedAllowsMove(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)
	folder := &docdom.DocFolder{ID: uuid.New(), ProjectID: projectID, Name: "F"}
	_ = repo.CreateFolder(ctx, folder)

	to := &folder.ID
	pos := 3
	got, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{FolderID: &to, Position: &pos})
	if err != nil || !change.Folder || !change.Position {
		t.Fatalf("change %+v err %v", change, err)
	}
	if got.FolderID == nil || *got.FolderID != folder.ID || !got.SourceLocked {
		t.Fatalf("got %+v", got)
	}
}

func TestUpdateDocument_UnlockThenWrite(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)

	unlock := false
	got, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock, CanLift: true})
	if err != nil || change != (docdom.DocChange{Lock: true}) {
		t.Fatalf("unlock: change %+v err %v", change, err)
	}
	if got.SourceLocked || !got.UpdatedAt.Equal(d.UpdatedAt) || got.Source == nil {
		t.Fatalf("unlock: got %+v", got)
	}
	if n := snapCount(t, repo, d.ID); n != 0 {
		t.Fatalf("unlock took %d snapshots", n)
	}
	if _, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB)}); err != nil || !change.Content {
		t.Fatalf("write after unlock: change %+v err %v", change, err)
	}

	// Locking again needs a source: this doc has one.
	lock := true
	if _, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &lock}); err != nil || !change.Lock {
		t.Fatalf("relock: change %+v err %v", change, err)
	}
}

func TestUpdateDocument_LockNeedsSource(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedDoc(repo, projectID, hashBlocksA, true)

	lock := true
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &lock}); !errors.Is(err, docdom.ErrDocLockNeedsSource) {
		t.Fatalf("err = %v, want ErrDocLockNeedsSource", err)
	}
	// With a source in the same write it can be locked.
	src := &docdom.DocSource{Repository: "paca", Path: "x.md"}
	got, change, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &lock, Source: src})
	if err != nil || !change.Lock || !change.Source || !got.SourceLocked {
		t.Fatalf("change %+v err %v got %+v", change, err, got)
	}
}
