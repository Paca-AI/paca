package docsvc_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	docsvc "github.com/Paca-AI/api/internal/service/doc"
)

// seedLockedBy is seedLocked with a recorded locker.
func seedLockedBy(t *testing.T, repo *fakeDocRepo, projectID, locker uuid.UUID) *docdom.Document {
	t.Helper()
	d := seedLocked(t, repo, projectID)
	d.LockedBy = &locker
	_ = repo.CreateDocument(context.Background(), d)
	return d
}

func wantLockForbidden(t *testing.T, err error, locker uuid.UUID) {
	t.Helper()
	var lf *docdom.LockForbiddenError
	if !errors.Is(err, docdom.ErrDocLockForbidden) || !errors.As(err, &lf) {
		t.Fatalf("err = %v, want ErrDocLockForbidden", err)
	}
	if lf.LockedBy == nil || *lf.LockedBy != locker {
		t.Fatalf("LockedBy = %v, want %v", lf.LockedBy, locker)
	}
}

func TestUpdateDocument_LockRecordsLocker(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedDoc(repo, projectID, hashBlocksA, true)
	me := uuid.New()

	lock := true
	src := &docdom.DocSource{Repository: "paca", Path: "x.md"}
	got, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &lock, Source: src, UpdatedBy: &me})
	if err != nil || got.LockedBy == nil || *got.LockedBy != me {
		t.Fatalf("err %v, LockedBy %v, want %v", err, got.LockedBy, me)
	}
	unlock := false
	got, _, err = svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock, UpdatedBy: &me})
	if err != nil || got.SourceLocked || got.LockedBy != nil {
		t.Fatalf("unlock by the locker: err %v, got %+v", err, got)
	}
}

func TestUpdateDocument_UnlockNeedsLockerOrPermission(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	locker, other := uuid.New(), uuid.New()
	d := seedLockedBy(t, repo, projectID, locker)
	unlock := false

	_, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock, UpdatedBy: &other})
	wantLockForbidden(t, err, locker)
	if stored, _ := repo.FindDocumentByID(ctx, d.ID); !stored.SourceLocked {
		t.Fatal("a refused unlock lifted the lock")
	}
	// An anonymous caller is not the locker either.
	_, _, err = svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock})
	wantLockForbidden(t, err, locker)

	got, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock, UpdatedBy: &other, CanLift: true})
	if err != nil || got.SourceLocked {
		t.Fatalf("permitted unlock: err %v got %+v", err, got)
	}
}

func TestUpdateDocument_LockedEditNeedsLockerOrPermission(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	locker, other := uuid.New(), uuid.New()
	d := seedLockedBy(t, repo, projectID, locker)
	// Naming the locked repository is no credential on its own.
	src := &docdom.DocSource{Repository: "paca", Path: "docs/plan.md", Commit: "def"}

	_, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src, UpdatedBy: &other})
	wantLockForbidden(t, err, locker)
	if stored, _ := repo.FindDocumentByID(ctx, d.ID); string(stored.Content) != hashBlocksA {
		t.Fatal("a refused edit changed the content")
	}

	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src, UpdatedBy: &locker}); err != nil {
		t.Fatalf("locker edit: %v", err)
	}
	src.Commit = "ghi"
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksA), Source: src, UpdatedBy: &other, CanLift: true}); err != nil {
		t.Fatalf("permitted edit: %v", err)
	}
	// The repository rule still holds for the locker: another repository is refused.
	bad := &docdom.DocSource{Repository: "other", Path: "x.md"}
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: bad, UpdatedBy: &locker}); !errors.Is(err, docdom.ErrDocLocked) {
		t.Fatalf("other repository: err = %v, want ErrDocLocked", err)
	}
}

// A lock with no recorded locker (the migration backfills them, so this is a
// row whose last editor was unknown) is gated like any other: a same-repository
// edit or an unlock needs docs:lock.
func TestUpdateDocument_NullLockerLockNeedsPermission(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	projectID := uuid.New()
	d := seedLocked(t, repo, projectID)
	other := uuid.New()

	src := &docdom.DocSource{Repository: "paca", Path: "docs/plan.md", Commit: "def"}
	_, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src, UpdatedBy: &other})
	if !errors.Is(err, docdom.ErrDocLockForbidden) {
		t.Fatalf("same-repository edit by a non-holder: err = %v, want ErrDocLockForbidden", err)
	}
	unlock := false
	_, _, err = svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Lock: &unlock, UpdatedBy: &other})
	if !errors.Is(err, docdom.ErrDocLockForbidden) {
		t.Fatalf("unlock by a non-holder: err = %v", err)
	}
	if _, _, err := svc.UpdateDocument(ctx, projectID, d.ID, docdom.UpdateDocumentInput{Content: raw(hashBlocksB), Source: src, UpdatedBy: &other, CanLift: true}); err != nil {
		t.Fatalf("docs:lock holder edit: %v", err)
	}
}

// The by-path write the coding agents use: it records the locker on create and
// refuses a later lock:false from anyone else, unless CanLift says docs:lock.
func TestUpsertDocumentByPath_LockRecordsAndGatesLocker(t *testing.T) {
	ctx := context.Background()
	repo := newFakeDocRepo()
	svc := docsvc.New(repo, nil)
	p := uuid.New()
	locker, other := uuid.New(), uuid.New()
	lock, unlock := true, false
	src := &docdom.DocSource{Repository: "paca", Path: "a.md"}
	in := func(actor uuid.UUID, l *bool, canLift bool) docdom.UpsertByPathInput {
		return docdom.UpsertByPathInput{ProjectID: p, Path: "Plans/a", Content: json.RawMessage(`[]`), Source: src, Lock: l, Actor: &actor,
			CanLift: func(context.Context, *docdom.Document) bool { return canLift }}
	}

	d, _, created, err := svc.UpsertDocumentByPath(ctx, in(locker, &lock, false))
	if err != nil || !created || d.LockedBy == nil || *d.LockedBy != locker {
		t.Fatalf("create: err %v created %v LockedBy %v", err, created, d.LockedBy)
	}
	_, _, _, err = svc.UpsertDocumentByPath(ctx, in(other, &unlock, false))
	wantLockForbidden(t, err, locker)
	if _, _, _, err = svc.UpsertDocumentByPath(ctx, in(other, &unlock, true)); err != nil {
		t.Fatalf("permitted unlock: %v", err)
	}
}
