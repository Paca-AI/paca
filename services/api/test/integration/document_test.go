package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
	authsvc "github.com/Paca-AI/api/internal/service/auth"
	docsvc "github.com/Paca-AI/api/internal/service/doc"
	projectsvc "github.com/Paca-AI/api/internal/service/project"
	sprintsvc "github.com/Paca-AI/api/internal/service/sprint"
	tasksvc "github.com/Paca-AI/api/internal/service/task"
	usersvc "github.com/Paca-AI/api/internal/service/user"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	"github.com/Paca-AI/api/internal/transport/http/router"
)

// ---------------------------------------------------------------------------
// Fake doc repository
// ---------------------------------------------------------------------------

type fakeDocRepoIT struct {
	mu        sync.RWMutex
	folders   map[uuid.UUID]*docdom.DocFolder
	docs      map[uuid.UUID]*docdom.Document
	snapshots map[uuid.UUID]*docdom.DocSnapshot
}

func newFakeDocRepoIT() *fakeDocRepoIT {
	return &fakeDocRepoIT{
		folders:   make(map[uuid.UUID]*docdom.DocFolder),
		docs:      make(map[uuid.UUID]*docdom.Document),
		snapshots: make(map[uuid.UUID]*docdom.DocSnapshot),
	}
}

// ListFolders returns the project's direct children of parentID (root when
// nil) in one page; the fake does not page.
func (r *fakeDocRepoIT) ListFolders(_ context.Context, projectID uuid.UUID, parentID *uuid.UUID, _ docdom.FolderFilter, _ *string, _ int) ([]*docdom.DocFolder, bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*docdom.DocFolder
	for _, f := range r.folders {
		if f.ProjectID != projectID {
			continue
		}
		if (parentID == nil) != (f.ParentID == nil) || (parentID != nil && *f.ParentID != *parentID) {
			continue
		}
		cp := *f
		out = append(out, &cp)
	}
	return out, false, nil
}

func (r *fakeDocRepoIT) FolderPath(context.Context, uuid.UUID, uuid.UUID) ([]*docdom.DocFolder, error) {
	return nil, nil
}

func (r *fakeDocRepoIT) ListAllFolders(_ context.Context, projectID uuid.UUID) ([]*docdom.DocFolder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*docdom.DocFolder
	for _, f := range r.folders {
		if f.ProjectID == projectID {
			cp := *f
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeDocRepoIT) FindFolderByID(_ context.Context, id uuid.UUID) (*docdom.DocFolder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	f, ok := r.folders[id]
	if !ok {
		return nil, docdom.ErrFolderNotFound
	}
	cp := *f
	return &cp, nil
}

func (r *fakeDocRepoIT) CreateFolder(_ context.Context, f *docdom.DocFolder) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *f
	r.folders[f.ID] = &cp
	return nil
}

func (r *fakeDocRepoIT) UpdateFolder(_ context.Context, f *docdom.DocFolder) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.folders[f.ID]; !ok {
		return docdom.ErrFolderNotFound
	}
	cp := *f
	r.folders[f.ID] = &cp
	return nil
}

func (r *fakeDocRepoIT) UpdateFolderAtomic(ctx context.Context, id uuid.UUID, decide func(*docdom.DocFolder, func(uuid.UUID) (*docdom.DocFolder, error)) error) (*docdom.DocFolder, error) {
	cur, err := r.FindFolderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := decide(cur, func(fid uuid.UUID) (*docdom.DocFolder, error) { return r.FindFolderByID(ctx, fid) }); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := *cur
	r.folders[id] = &st
	return cur, nil
}

func (r *fakeDocRepoIT) DeleteFolder(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.folders, id)
	return nil
}

// ListDocuments ignores cursor/limit — no test in this file exercises
// pagination, so it returns every matching document.
func (r *fakeDocRepoIT) ListDocuments(_ context.Context, projectID uuid.UUID, filter docdom.DocumentFilter, _ *string, _ int) ([]*docdom.Document, bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*docdom.Document
	for _, d := range r.docs {
		if d.ProjectID != projectID || d.DeletedAt != nil {
			continue
		}
		if filter.FolderID != nil && (d.FolderID == nil || *d.FolderID != *filter.FolderID) {
			continue
		}
		if filter.RootOnly && filter.FolderID == nil && d.FolderID != nil {
			continue
		}
		if filter.Search != "" && !strings.Contains(strings.ToLower(d.Title), strings.ToLower(filter.Search)) {
			continue
		}
		cp := *d
		out = append(out, &cp)
	}
	return out, false, nil
}

func (r *fakeDocRepoIT) ListAllDocuments(ctx context.Context, projectID uuid.UUID) ([]*docdom.Document, error) {
	docs, _, err := r.ListDocuments(ctx, projectID, docdom.DocumentFilter{}, nil, 0)
	return docs, err
}

func (r *fakeDocRepoIT) SearchDocuments(context.Context, uuid.UUID, string, int) ([]*docdom.Document, error) {
	return nil, nil
}

func (r *fakeDocRepoIT) FindDocumentByID(_ context.Context, id uuid.UUID) (*docdom.Document, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.docs[id]
	if !ok || d.DeletedAt != nil {
		return nil, docdom.ErrDocNotFound
	}
	cp := *d
	return &cp, nil
}

func (r *fakeDocRepoIT) CreateDocument(_ context.Context, d *docdom.Document) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *d
	r.docs[d.ID] = &cp
	return nil
}

func (r *fakeDocRepoIT) UpdateDocument(_ context.Context, d *docdom.Document) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.docs[d.ID]; !ok {
		return docdom.ErrDocNotFound
	}
	cp := *d
	r.docs[d.ID] = &cp
	return nil
}

func (r *fakeDocRepoIT) UpdateDocumentAtomic(ctx context.Context, id uuid.UUID, decide func(*docdom.Document) error) (*docdom.Document, error) {
	cur, err := r.FindDocumentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := *cur
	if err := decide(&cp); err != nil {
		if errors.Is(err, docdom.ErrNoChange) {
			return cur, nil // nothing written, as the real repository does
		}
		return nil, err
	}
	cur = &cp
	r.mu.Lock()
	defer r.mu.Unlock()
	st := *cur
	r.docs[id] = &st
	return cur, nil
}

func (r *fakeDocRepoIT) DeleteDocument(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.docs[id]
	if !ok || d.DeletedAt != nil {
		return docdom.ErrDocNotFound
	}
	now := time.Now()
	d.DeletedAt = &now
	return nil
}

func (r *fakeDocRepoIT) ListSnapshots(_ context.Context, documentID uuid.UUID, contentHash *string, cursorAfter *string, limit int) ([]*docdom.DocSnapshot, bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*docdom.DocSnapshot
	for _, s := range r.snapshots {
		if contentHash != nil && (s.ContentHash == nil || *s.ContentHash != *contentHash) {
			continue
		}
		if s.DocumentID == documentID {
			cp := *s
			out = append(out, &cp)
		}
	}
	// Newest first, as the real repository returns them.
	sort.Slice(out, func(i, j int) bool { return out[i].SnapshotNumber > out[j].SnapshotNumber })
	if cursorAfter != nil {
		n, err := docdom.DecodeSnapshotCursor(*cursorAfter)
		if err != nil {
			return nil, false, err
		}
		i := 0
		for i < len(out) && out[i].SnapshotNumber >= n {
			i++
		}
		out = out[i:]
	}
	hasMore := limit > 0 && len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

func (r *fakeDocRepoIT) FindSnapshotByID(_ context.Context, id uuid.UUID) (*docdom.DocSnapshot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.snapshots[id]
	if !ok {
		return nil, docdom.ErrSnapshotNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *fakeDocRepoIT) FindLatestSnapshot(_ context.Context, documentID uuid.UUID) (*docdom.DocSnapshot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var latest *docdom.DocSnapshot
	for _, s := range r.snapshots {
		if s.DocumentID != documentID {
			continue
		}
		if latest == nil || s.SnapshotNumber > latest.SnapshotNumber {
			cp := *s
			latest = &cp
		}
	}
	return latest, nil
}

func (r *fakeDocRepoIT) CreateSnapshot(_ context.Context, s *docdom.DocSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	maxNum := int64(0)
	for _, existing := range r.snapshots {
		if existing.DocumentID == s.DocumentID && existing.SnapshotNumber > maxNum {
			maxNum = existing.SnapshotNumber
		}
	}
	s.SnapshotNumber = maxNum + 1
	cp := *s
	r.snapshots[s.ID] = &cp
	return nil
}

func (r *fakeDocRepoIT) DeleteRecentSnapshotsExcept(_ context.Context, documentID uuid.UUID, excludeID uuid.UUID, since time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.snapshots {
		if s.DocumentID == documentID && s.ID != excludeID && !s.CreatedAt.Before(since) {
			delete(r.snapshots, id)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Doc member lookup stub — resolves any actor to a ProjectMember whose ID
// is the agent ID (when present) or the user UUID.
// ---------------------------------------------------------------------------

// The one deliberate exception mirrors production: userdom.SystemActorUserID
// with no agentID (the shared agent API key used without X-Agent-ID) never
// resolves, since that identity is never itself a project member.
type fakeDocMemberLookup struct{}

func (f *fakeDocMemberLookup) FindMember(_ context.Context, _, actorID uuid.UUID) (*projectdom.ProjectMember, error) {
	if actorID == userdom.SystemActorUserID {
		return nil, projectdom.ErrMemberNotFound
	}
	return &projectdom.ProjectMember{ID: actorID}, nil
}

// noDocTreesIT leaves the DocTree gate nothing to authorize: these tests cover
// the handlers, and the gate has its own (middleware and e2e).
type noDocTreesIT struct{}

func (noDocTreesIT) DocTree(context.Context, uuid.UUID, uuid.UUID) (*docdom.Tree, error) {
	return nil, nil
}

func (noDocTreesIT) DocFolderAncestors(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

// ---------------------------------------------------------------------------
// Router builder
// ---------------------------------------------------------------------------

func buildDocTestRouter(docRepo *fakeDocRepoIT, store *projectPermStore) http.Handler {
	tm := jwttoken.New(testSecret, 15*time.Minute, 168*time.Hour)
	refreshStore := &fakeRefreshStore{}
	userRepo := newFakeUserRepo()
	authService := authsvc.New(userRepo, tm, refreshStore, 168*time.Hour, 24*time.Hour)
	userService := usersvc.New(userRepo)
	projectRepo := newFakeProjectRepo()
	taskRepo := newFakeTaskRepoIT()
	projectService := projectsvc.New(projectRepo, taskRepo, nil)
	taskService := tasksvc.New(taskRepo)
	sprintRepo := newFakeSprintRepoIT()
	viewRepo := newFakeViewRepoIT()
	sprintService := sprintsvc.New(sprintRepo, taskRepo, nil)
	viewService := sprintsvc.NewViewService(viewRepo, sprintRepo, taskRepo, nil)
	activityRepo := newFakeTaskActivityRepo()
	activityService := tasksvc.NewActivityService(activitysvc.New(activityRepo, &fakeActivityMemberRepo{}, nil), taskRepo, &fakeActivityMemberRepo{})
	docService := docsvc.New(docRepo, &fakeDocMemberLookup{})
	docActivityService := docsvc.NewActivityService(activitysvc.New(newFakeTaskActivityRepo(), &fakeDocMemberLookup{}, nil), docRepo)
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	return router.New(router.Deps{
		TokenManager: tm,
		IAM:          newIAM(store),
		Health:       handler.NewHealthHandler(),
		Auth:         handler.NewAuthHandler(authService, testCookieCfg),
		User:         handler.NewUserHandler(userService),
		Project:      handler.NewProjectHandler(projectService, newIAM(store)),
		Task:         handler.NewTaskHandler(taskService, viewService, activityService),
		Sprint:       handler.NewSprintHandler(sprintService, viewService),
		View:         handler.NewViewHandler(viewService),
		Document:     handler.NewDocumentHandler(docService, docActivityService),
		DocTrees:     noDocTreesIT{},
		Log:          log,
	})
}

func issueDocToken(t *testing.T, subject string) string {
	t.Helper()
	tm := jwttoken.New(testSecret, 15*time.Minute, 168*time.Hour)
	tok, err := tm.IssueAccess(subject, "doc-user", "USER", "fam-doc", false)
	if err != nil {
		t.Fatalf("issue doc token: %v", err)
	}
	return tok
}

// docIDFrom decodes data.id from a handler JSON response.
func docIDFrom(t *testing.T, label string, body []byte) string {
	t.Helper()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode %s response: %v", label, err)
	}
	id, _ := env.Data["id"].(string)
	if id == "" {
		t.Fatalf("missing id in %s response: %s", label, string(body))
	}
	return id
}

// docListCount decodes data.items and returns its length.
func docListCount(t *testing.T, body []byte) int {
	t.Helper()
	var env struct {
		Data struct {
			Items []any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	return len(env.Data.Items)
}

// ---------------------------------------------------------------------------
// Folder tests
// ---------------------------------------------------------------------------

func TestIntegrationDocFolders_CRUD(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite, iam.ActionDocsDelete},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs/folders", projectID)

	// Create folder
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{
		"name": "Architecture",
	}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create folder: expected 201, got %d (%s)", createW.Code, createW.Body.String())
	}
	folderID := docIDFrom(t, "folder", createW.Body.Bytes())

	// List folders
	listW := serve(r, authedJSONReq(t.Context(), http.MethodGet, base, tok, nil))
	if listW.Code != http.StatusOK {
		t.Fatalf("list folders: expected 200, got %d (%s)", listW.Code, listW.Body.String())
	}
	if count := docListCount(t, listW.Body.Bytes()); count != 1 {
		t.Errorf("expected 1 folder, got %d", count)
	}

	// Update folder
	patchW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, base+"/"+folderID, tok, map[string]any{
		"name": "Architecture & Design",
	}))
	if patchW.Code != http.StatusOK {
		t.Fatalf("update folder: expected 200, got %d (%s)", patchW.Code, patchW.Body.String())
	}

	// Delete folder
	delW := serve(r, authedJSONReq(t.Context(), http.MethodDelete, base+"/"+folderID, tok, nil))
	if delW.Code != http.StatusNoContent {
		t.Fatalf("delete folder: expected 204, got %d (%s)", delW.Code, delW.Body.String())
	}

	// Verify removed from list
	listAfterW := serve(r, authedJSONReq(t.Context(), http.MethodGet, base, tok, nil))
	if count := docListCount(t, listAfterW.Body.Bytes()); count != 0 {
		t.Errorf("expected 0 folders after delete, got %d", count)
	}
}

func TestIntegrationDocFolders_InvalidNameReturns400(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		fmt.Sprintf("/api/v1/projects/%s/docs/folders", projectID), tok, map[string]any{"name": "   "}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_FOLDER_NAME_INVALID" {
		t.Errorf("expected DOC_FOLDER_NAME_INVALID, got %q", code)
	}
}

func TestIntegrationDocFolders_DeleteNotFoundReturns404(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsDelete},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodDelete,
		fmt.Sprintf("/api/v1/projects/%s/docs/folders/%s", projectID, uuid.New()), tok, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_FOLDER_NOT_FOUND" {
		t.Errorf("expected DOC_FOLDER_NOT_FOUND, got %q", code)
	}
}

func TestIntegrationDocFolders_NoPermissionReturns403(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead}, // read-only, no write
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		fmt.Sprintf("/api/v1/projects/%s/docs/folders", projectID), tok, map[string]any{"name": "X"}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d (%s)", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Document CRUD tests
// ---------------------------------------------------------------------------

func TestIntegrationDocuments_CRUD(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite, iam.ActionDocsDelete},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	// Create document
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{
		"title":   "Getting Started",
		"content": json.RawMessage(`[]`),
	}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create document: expected 201, got %d (%s)", createW.Code, createW.Body.String())
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())

	// List documents
	listW := serve(r, authedJSONReq(t.Context(), http.MethodGet, base, tok, nil))
	if listW.Code != http.StatusOK {
		t.Fatalf("list documents: expected 200, got %d (%s)", listW.Code, listW.Body.String())
	}
	if count := docListCount(t, listW.Body.Bytes()); count != 1 {
		t.Errorf("expected 1 document, got %d", count)
	}

	// Get document
	getW := serve(r, authedJSONReq(t.Context(), http.MethodGet, base+"/"+docID, tok, nil))
	if getW.Code != http.StatusOK {
		t.Fatalf("get document: expected 200, got %d (%s)", getW.Code, getW.Body.String())
	}

	// Update document title
	patchW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, base+"/"+docID, tok, map[string]any{
		"title": "Getting Started Guide",
	}))
	if patchW.Code != http.StatusOK {
		t.Fatalf("update document: expected 200, got %d (%s)", patchW.Code, patchW.Body.String())
	}

	// Delete document
	delW := serve(r, authedJSONReq(t.Context(), http.MethodDelete, base+"/"+docID, tok, nil))
	if delW.Code != http.StatusNoContent {
		t.Fatalf("delete document: expected 204, got %d (%s)", delW.Code, delW.Body.String())
	}

	// Verify gone
	listAfterW := serve(r, authedJSONReq(t.Context(), http.MethodGet, base, tok, nil))
	if count := docListCount(t, listAfterW.Body.Bytes()); count != 0 {
		t.Errorf("expected 0 documents after delete, got %d", count)
	}
}

func TestIntegrationDocuments_GetNotFoundReturns404(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodGet,
		fmt.Sprintf("/api/v1/projects/%s/docs/%s", projectID, uuid.New()), tok, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_NOT_FOUND" {
		t.Errorf("expected DOC_NOT_FOUND, got %q", code)
	}
}

func TestIntegrationDocuments_EmptyTitleCreatesUntitled(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		fmt.Sprintf("/api/v1/projects/%s/docs", projectID), tok, map[string]any{"title": "   "}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (%s)", w.Code, w.Body.String())
	}

	// Confirm the title was set to "Untitled"
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if title, _ := env.Data["title"].(string); title != "Untitled" {
		t.Errorf("expected title=Untitled, got %q", title)
	}
}

func TestIntegrationDocuments_UpdateWithEmptyTitleReturns400(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{"title": "Doc"}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())

	patchW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, base+"/"+docID, tok, map[string]any{"title": "   "}))
	if patchW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", patchW.Code, patchW.Body.String())
	}
	if code := decodeErrorCode(t, patchW); code != "DOC_TITLE_INVALID" {
		t.Errorf("expected DOC_TITLE_INVALID, got %q", code)
	}
}

func TestIntegrationDocuments_FilterByFolder(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	docBase := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)
	folderBase := fmt.Sprintf("/api/v1/projects/%s/docs/folders", projectID)

	// Create a folder
	fW := serve(r, authedJSONReq(t.Context(), http.MethodPost, folderBase, tok, map[string]any{"name": "API Docs"}))
	if fW.Code != http.StatusCreated {
		t.Fatalf("create folder: expected 201, got %d", fW.Code)
	}
	folderID := docIDFrom(t, "folder", fW.Body.Bytes())

	// Create one doc in the folder and one at root
	serve(r, authedJSONReq(t.Context(), http.MethodPost, docBase, tok, map[string]any{
		"title":     "In Folder",
		"folder_id": folderID,
	}))
	serve(r, authedJSONReq(t.Context(), http.MethodPost, docBase, tok, map[string]any{
		"title": "Root Doc",
	}))

	// List all — expect 2
	all := serve(r, authedJSONReq(t.Context(), http.MethodGet, docBase, tok, nil))
	if count := docListCount(t, all.Body.Bytes()); count != 2 {
		t.Errorf("expected 2 documents total, got %d", count)
	}

	// Filter by folder — expect 1
	filtered := serve(r, authedJSONReq(t.Context(), http.MethodGet,
		docBase+"?folder_id="+folderID, tok, nil))
	if count := docListCount(t, filtered.Body.Bytes()); count != 1 {
		t.Errorf("expected 1 document in folder, got %d", count)
	}
}

// ---------------------------------------------------------------------------
// Snapshot tests
// ---------------------------------------------------------------------------

func TestIntegrationDocuments_Snapshots(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	// Create document with initial content
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{
		"title":   "API Reference",
		"content": json.RawMessage(`[{"type":"paragraph","content":[{"type":"text","text":"v1"}]}]`),
	}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())
	snapBase := base + "/" + docID + "/snapshots"

	// No snapshots initially
	listW := serve(r, authedJSONReq(t.Context(), http.MethodGet, snapBase, tok, nil))
	if listW.Code != http.StatusOK {
		t.Fatalf("list snapshots: expected 200, got %d", listW.Code)
	}
	if count := docListCount(t, listW.Body.Bytes()); count != 0 {
		t.Errorf("expected 0 snapshots initially, got %d", count)
	}

	// Update content — triggers snapshot creation
	patchW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, base+"/"+docID, tok, map[string]any{
		"content": json.RawMessage(`[{"type":"paragraph","content":[{"type":"text","text":"v2"}]}]`),
	}))
	if patchW.Code != http.StatusOK {
		t.Fatalf("update: expected 200, got %d (%s)", patchW.Code, patchW.Body.String())
	}

	// Now 1 snapshot
	listAfterW := serve(r, authedJSONReq(t.Context(), http.MethodGet, snapBase, tok, nil))
	if count := docListCount(t, listAfterW.Body.Bytes()); count != 1 {
		t.Errorf("expected 1 snapshot after content change, got %d", count)
	}

	// Get the snapshot by ID
	snapID := func() string {
		var env struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(listAfterW.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal snapshot list: %v", err)
		}
		if len(env.Data.Items) == 0 {
			return ""
		}
		id, _ := env.Data.Items[0]["id"].(string)
		return id
	}()
	if snapID == "" {
		t.Fatal("could not extract snapshot id")
	}

	getSnapW := serve(r, authedJSONReq(t.Context(), http.MethodGet, snapBase+"/"+snapID, tok, nil))
	if getSnapW.Code != http.StatusOK {
		t.Fatalf("get snapshot: expected 200, got %d (%s)", getSnapW.Code, getSnapW.Body.String())
	}
}

func TestIntegrationDocuments_SnapshotNotFoundReturns404(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	// Create document first
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{"title": "Doc"}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())

	w := serve(r, authedJSONReq(t.Context(), http.MethodGet,
		fmt.Sprintf("%s/%s/snapshots/%s", base, docID, uuid.New()), tok, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_SNAPSHOT_NOT_FOUND" {
		t.Errorf("expected DOC_SNAPSHOT_NOT_FOUND, got %q", code)
	}
}

// ---------------------------------------------------------------------------
// Activity / comment tests
// ---------------------------------------------------------------------------

func TestIntegrationDocuments_Comments_CRUD(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	userID := uuid.NewString()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, userID)
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	// Create document
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{"title": "Doc"}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())
	actBase := base + "/" + docID
	commentBase := actBase + "/comments"

	// Add comment
	addW := serve(r, authedJSONReq(t.Context(), http.MethodPost, commentBase, tok, map[string]any{
		"content": []map[string]any{{"type": "paragraph", "content": []map[string]any{{"type": "text", "text": "Great documentation!"}}}},
	}))
	if addW.Code != http.StatusCreated {
		t.Fatalf("add comment: expected 201, got %d (%s)", addW.Code, addW.Body.String())
	}
	commentID := docIDFrom(t, "comment", addW.Body.Bytes())

	// List activities — should include at least the comment (system events like
	// doc.created go through the Valkey stream and are persisted by the
	// DocActivityConsumer; the consumer does not run in integration tests so
	// only comment activities are written directly to the DB here).
	activitiesW := serve(r, authedJSONReq(t.Context(), http.MethodGet, actBase+"/activities", tok, nil))
	if activitiesW.Code != http.StatusOK {
		t.Fatalf("list activities: expected 200, got %d (%s)", activitiesW.Code, activitiesW.Body.String())
	}
	actCount := docListCount(t, activitiesW.Body.Bytes())
	if actCount < 1 {
		t.Errorf("expected at least 1 activity, got %d", actCount)
	}

	// Update comment
	patchW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, commentBase+"/"+commentID, tok, map[string]any{
		"content": []map[string]any{{"type": "paragraph", "content": []map[string]any{{"type": "text", "text": "Excellent documentation!"}}}},
	}))
	if patchW.Code != http.StatusOK {
		t.Fatalf("update comment: expected 200, got %d (%s)", patchW.Code, patchW.Body.String())
	}

	// Delete comment
	delW := serve(r, authedJSONReq(t.Context(), http.MethodDelete, commentBase+"/"+commentID, tok, nil))
	if delW.Code != http.StatusNoContent {
		t.Fatalf("delete comment: expected 204, got %d (%s)", delW.Code, delW.Body.String())
	}
}

func TestIntegrationDocuments_AddEmptyCommentReturns400(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	// Create document
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{"title": "Doc"}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		base+"/"+docID+"/comments", tok, map[string]any{"content": "   "}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_COMMENT_CONTENT_INVALID" {
		t.Errorf("expected DOC_COMMENT_CONTENT_INVALID, got %q", code)
	}
}

// TestIntegrationDocuments_AddStringCommentReturns400 guards against GitHub
// issue #233: a bare JSON string (not a BlockNote block array, and not the
// legacy {"text": "..."} shape) must be rejected rather than stored, since
// the web app's block renderers crash on it.
func TestIntegrationDocuments_AddStringCommentReturns400(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead, iam.ActionDocsWrite},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	base := fmt.Sprintf("/api/v1/projects/%s/docs", projectID)

	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, base, tok, map[string]any{"title": "Doc"}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d", createW.Code)
	}
	docID := docIDFrom(t, "document", createW.Body.Bytes())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		base+"/"+docID+"/comments", tok, map[string]any{"content": "just a plain string"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d (%s)", w.Code, w.Body.String())
	}
	if code := decodeErrorCode(t, w); code != "DOC_COMMENT_CONTENT_INVALID" {
		t.Errorf("expected DOC_COMMENT_CONTENT_INVALID, got %q", code)
	}
}

// ---------------------------------------------------------------------------
// Authorization tests
// ---------------------------------------------------------------------------

func TestIntegrationDocuments_UnauthenticatedReturns401(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{}
	r := buildDocTestRouter(docRepo, store)

	// No token — request without Authorization header
	req := authedJSONReq(t.Context(), http.MethodGet,
		fmt.Sprintf("/api/v1/projects/%s/docs", projectID), "", nil)
	req.Header.Del("Authorization")
	w := serve(r, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestIntegrationDocuments_ForbiddenReturns403(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	projectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			projectID: {iam.ActionDocsRead}, // read-only
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())

	w := serve(r, authedJSONReq(t.Context(), http.MethodPost,
		fmt.Sprintf("/api/v1/projects/%s/docs", projectID), tok, map[string]any{"title": "X"}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d (%s)", w.Code, w.Body.String())
	}
}

// TestIntegrationDocuments_CrossProjectAccessReturns404 is the end-to-end
// regression test for GHSA-xwmv-9c7h-g947: document routes authorize the
// caller against the :projectId in the URL, but a docs.write/docs.read
// member of ANY project could previously mutate, read, or comment on a
// document that actually belongs to a different project, just by knowing
// its UUID. Every operation below targets victimDocID through attackerProj's
// URL — none of them may succeed, and the victim document/its data must be
// left completely untouched.
func TestIntegrationDocuments_CrossProjectAccessReturns404(t *testing.T) {
	docRepo := newFakeDocRepoIT()
	victimProjectID := uuid.New()
	attackerProjectID := uuid.New()
	store := &projectPermStore{
		projectPerms: map[uuid.UUID][]iam.Action{
			// The attacker legitimately holds docs.read/docs.write in their
			// own project — that alone must not grant access to another
			// project's documents by UUID.
			victimProjectID:   {iam.ActionDocsRead, iam.ActionDocsWrite, iam.ActionDocsDelete},
			attackerProjectID: {iam.ActionDocsRead, iam.ActionDocsWrite, iam.ActionDocsDelete},
		},
	}
	r := buildDocTestRouter(docRepo, store)
	tok := issueDocToken(t, uuid.NewString())
	victimBase := fmt.Sprintf("/api/v1/projects/%s/docs", victimProjectID)
	attackerBase := fmt.Sprintf("/api/v1/projects/%s/docs", attackerProjectID)

	// Set up the victim's document, with a snapshot (via a legitimate
	// same-project update) and a comment.
	createW := serve(r, authedJSONReq(t.Context(), http.MethodPost, victimBase, tok, map[string]any{
		"title":   "Victim Doc",
		"content": []map[string]any{{"type": "paragraph"}},
	}))
	if createW.Code != http.StatusCreated {
		t.Fatalf("create victim doc: expected 201, got %d (%s)", createW.Code, createW.Body.String())
	}
	victimDocID := docIDFrom(t, "document", createW.Body.Bytes())
	victimDocPath := victimBase + "/" + victimDocID

	updW := serve(r, authedJSONReq(t.Context(), http.MethodPatch, victimDocPath, tok, map[string]any{
		"content": []map[string]any{{"type": "paragraph"}, {"type": "heading"}},
	}))
	if updW.Code != http.StatusOK {
		t.Fatalf("seed snapshot via same-project update: expected 200, got %d (%s)", updW.Code, updW.Body.String())
	}
	snapsW := serve(r, authedJSONReq(t.Context(), http.MethodGet, victimDocPath+"/snapshots", tok, nil))
	if snapsW.Code != http.StatusOK || docListCount(t, snapsW.Body.Bytes()) != 1 {
		t.Fatalf("expected 1 snapshot on victim doc, got code=%d body=%s", snapsW.Code, snapsW.Body.String())
	}
	var snapEnv struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(snapsW.Body.Bytes(), &snapEnv); err != nil || len(snapEnv.Data.Items) != 1 {
		t.Fatalf("decode snapshot list: err=%v body=%s", err, snapsW.Body.String())
	}
	victimSnapshotID := snapEnv.Data.Items[0].ID

	commentW := serve(r, authedJSONReq(t.Context(), http.MethodPost, victimDocPath+"/comments", tok, map[string]any{
		"content": []map[string]any{{"type": "paragraph", "content": []map[string]any{{"type": "text", "text": "legit comment"}}}},
	}))
	if commentW.Code != http.StatusCreated {
		t.Fatalf("seed comment via same-project request: expected 201, got %d (%s)", commentW.Code, commentW.Body.String())
	}

	attackerDocPath := attackerBase + "/" + victimDocID

	// PACA-001: cross-project mutation.
	if w := serve(r, authedJSONReq(t.Context(), http.MethodPatch, attackerDocPath, tok, map[string]any{"title": "Pwned"})); w.Code != http.StatusNotFound {
		t.Errorf("cross-project PATCH: expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	// PACA-001: cross-project comment injection.
	if w := serve(r, authedJSONReq(t.Context(), http.MethodPost, attackerDocPath+"/comments", tok, map[string]any{
		"content": []map[string]any{{"type": "paragraph", "content": []map[string]any{{"type": "text", "text": "injected"}}}},
	})); w.Code != http.StatusNotFound {
		t.Errorf("cross-project comment: expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	// PACA-002: cross-project snapshot list/read disclosure.
	if w := serve(r, authedJSONReq(t.Context(), http.MethodGet, attackerDocPath+"/snapshots", tok, nil)); w.Code != http.StatusNotFound {
		t.Errorf("cross-project ListSnapshots: expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	if w := serve(r, authedJSONReq(t.Context(), http.MethodGet, attackerDocPath+"/snapshots/"+victimSnapshotID, tok, nil)); w.Code != http.StatusNotFound {
		t.Errorf("cross-project GetSnapshot: expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	// PACA-002: cross-project activity/history disclosure.
	if w := serve(r, authedJSONReq(t.Context(), http.MethodGet, attackerDocPath+"/activities", tok, nil)); w.Code != http.StatusNotFound {
		t.Errorf("cross-project ListActivities: expected 404, got %d (%s)", w.Code, w.Body.String())
	}
	// PACA-001: cross-project deletion — checked last since a broken fix
	// would remove the document the assertions above depend on.
	if w := serve(r, authedJSONReq(t.Context(), http.MethodDelete, attackerDocPath, tok, nil)); w.Code != http.StatusNotFound {
		t.Errorf("cross-project DELETE: expected 404, got %d (%s)", w.Code, w.Body.String())
	}

	// The victim document must be completely untouched by every rejected
	// cross-project request above.
	getW := serve(r, authedJSONReq(t.Context(), http.MethodGet, victimDocPath, tok, nil))
	if getW.Code != http.StatusOK {
		t.Fatalf("victim doc should still exist: expected 200, got %d (%s)", getW.Code, getW.Body.String())
	}
	var docEnv struct {
		Data struct {
			Title string `json:"title"`
		} `json:"data"`
	}
	if err := json.Unmarshal(getW.Body.Bytes(), &docEnv); err != nil {
		t.Fatalf("decode victim doc: %v", err)
	}
	if docEnv.Data.Title != "Victim Doc" {
		t.Errorf("victim doc title must be unchanged, got %q", docEnv.Data.Title)
	}
}

func (r *fakeDocRepoIT) ResolveDocPath(context.Context, uuid.UUID, []string, string) (*docdom.DocPathResolution, error) {
	return &docdom.DocPathResolution{}, nil
}

func (r *fakeDocRepoIT) WriteDocumentAtPath(context.Context, docdom.DocPathWrite) (*docdom.DocPathWriteResult, error) {
	return nil, errors.New("by-path writes are not used by these tests")
}
