package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// scopeRecordingInitiativeSvc records the scopes attached to the contexts it
// is called with.
type scopeRecordingInitiativeSvc struct {
	initiativedom.Service
	projectID uuid.UUID

	listScope              *iam.Node
	taskScopes             map[string]*iam.Node
	hasList, hasTaskScopes bool
}

func (s *scopeRecordingInitiativeSvc) List(ctx context.Context, _ initiativedom.Filter, _ string, _ int) ([]*initiativedom.Initiative, string, error) {
	s.listScope, s.hasList = iam.ScopeFrom(ctx, "initiative")
	return []*initiativedom.Initiative{{ID: uuid.New()}}, "", nil
}

func (s *scopeRecordingInitiativeSvc) ProjectIDs(context.Context, []uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{s.projectID}, nil
}

func (s *scopeRecordingInitiativeSvc) Work(ctx context.Context, _ []uuid.UUID) (map[uuid.UUID]initiativedom.Work, error) {
	s.taskScopes, s.hasTaskScopes = iam.ProjectScopesFrom(ctx, "task")
	return nil, nil
}

func (s *scopeRecordingInitiativeSvc) ListTasks(ctx context.Context, _ uuid.UUID, _ string, _ int) ([]*initiativedom.LinkedTask, string, error) {
	s.taskScopes, s.hasTaskScopes = iam.ProjectScopesFrom(ctx, "task")
	return nil, "", nil
}

func (s *scopeRecordingInitiativeSvc) ListForTask(ctx context.Context, _, _ uuid.UUID) ([]initiativedom.TaskInitiative, error) {
	s.listScope, s.hasList = iam.ScopeFrom(ctx, "initiative")
	s.taskScopes, s.hasTaskScopes = iam.ProjectScopesFrom(ctx, "task")
	return nil, nil
}

type fakeInitiativeScoper struct {
	fakeScoper
	platform *iam.Node
}

func (f *fakeInitiativeScoper) ListPlatformScope(context.Context, iam.Principal, string, string) (*iam.Node, error) {
	return f.platform, f.err
}

func serveInitiatives(h *handler.InitiativeHandler, target string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Use(claimsMiddleware(uuid.NewString()))
	r.Get("/initiatives", h.List)
	r.Get("/initiatives/{initiativeId}/tasks", h.ListTasks)
	r.Get("/projects/{projectId}/tasks/{taskId}/initiatives", h.ListForTask)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
	return rec
}

func TestInitiativeHandler_TaskInitiativeScopes(t *testing.T) {
	project := uuid.NewString()
	path := "/projects/" + project + "/tasks/" + uuid.NewString() + "/initiatives"
	svc := &scopeRecordingInitiativeSvc{}
	h := handler.NewInitiativeHandler(svc)
	if rec := serveInitiatives(h, path); rec.Code != http.StatusOK {
		t.Fatalf("without scoper: %d %s", rec.Code, rec.Body)
	}
	if !svc.hasList || !svc.listScope.DeniesAll() || !svc.hasTaskScopes || len(svc.taskScopes) != 0 {
		t.Fatal("missing scoper must deny both lists")
	}

	onlyOne := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{uuid.NewString()}}
	h.WithListScoper(&fakeInitiativeScoper{fakeScoper: fakeScoper{node: iam.True()}, platform: onlyOne})
	if rec := serveInitiatives(h, path); rec.Code != http.StatusOK {
		t.Fatalf("with scoper: %d %s", rec.Code, rec.Body)
	}
	if svc.listScope != onlyOne || len(svc.taskScopes) != 1 || svc.taskScopes[project] != iam.True() {
		t.Fatalf("initiative scope %v, task scopes %v", svc.listScope, svc.taskScopes)
	}
}

func TestInitiativeHandler_AttachesScopes(t *testing.T) {
	onlyOne := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{"i1"}}
	svc := &scopeRecordingInitiativeSvc{projectID: uuid.New()}
	h := handler.NewInitiativeHandler(svc).
		WithListScoper(&fakeInitiativeScoper{fakeScoper: fakeScoper{node: iam.True()}, platform: onlyOne})

	if rec := serveInitiatives(h, "/initiatives"); rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if !svc.hasList || svc.listScope != onlyOne {
		t.Fatalf("list scope = %+v (attached=%v)", svc.listScope, svc.hasList)
	}
	if !svc.hasTaskScopes || svc.taskScopes[svc.projectID.String()] != iam.True() {
		t.Fatalf("work scopes = %+v (attached=%v)", svc.taskScopes, svc.hasTaskScopes)
	}

	svc.hasTaskScopes = false
	if rec := serveInitiatives(h, "/initiatives/"+uuid.NewString()+"/tasks"); rec.Code != http.StatusOK {
		t.Fatalf("tasks: %d %s", rec.Code, rec.Body)
	}
	if !svc.hasTaskScopes {
		t.Fatal("tasks listed without scopes")
	}
}

// A repository treats a context without scopes as unrestricted, so a handler
// that cannot resolve any must attach ones that allow nothing.
func TestInitiativeHandler_WithoutScoperDeniesAll(t *testing.T) {
	svc := &scopeRecordingInitiativeSvc{projectID: uuid.New()}
	h := handler.NewInitiativeHandler(svc)

	if rec := serveInitiatives(h, "/initiatives"); rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if !svc.hasList || !svc.listScope.DeniesAll() {
		t.Fatalf("list scope = %+v (attached=%v)", svc.listScope, svc.hasList)
	}
	if !svc.hasTaskScopes || len(svc.taskScopes) != 0 {
		t.Fatalf("work scopes = %+v (attached=%v)", svc.taskScopes, svc.hasTaskScopes)
	}
}

func TestInitiativeHandler_ScoperErrorFailsClosed(t *testing.T) {
	svc := &scopeRecordingInitiativeSvc{projectID: uuid.New()}
	h := handler.NewInitiativeHandler(svc).
		WithListScoper(&fakeInitiativeScoper{fakeScoper: fakeScoper{err: errors.New("db down")}})

	for _, target := range []string{"/initiatives", "/initiatives/" + uuid.NewString() + "/tasks"} {
		if rec := serveInitiatives(h, target); rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
	if svc.hasList || svc.hasTaskScopes {
		t.Fatal("the service was queried after a scoper error")
	}
}
