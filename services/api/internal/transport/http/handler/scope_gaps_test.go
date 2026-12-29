package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	annotationdom "github.com/Paca-AI/api/internal/domain/annotation"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// scopeRecordingAnnotationSvc records the scope the handler attached to the
// context it calls the service with.
type scopeRecordingAnnotationSvc struct {
	annotationdom.Service
	calls []string
	scope *iam.Node
	hasIt bool
}

func (s *scopeRecordingAnnotationSvc) record(ctx context.Context, call string) {
	s.calls = append(s.calls, call)
	s.scope, s.hasIt = iam.ScopeFrom(ctx, "annotation")
}

func (s *scopeRecordingAnnotationSvc) ListForPage(ctx context.Context, _, _, _ uuid.UUID, _ string) ([]*annotationdom.PageAnnotation, error) {
	s.record(ctx, "page")
	return nil, nil
}

func (s *scopeRecordingAnnotationSvc) ListForPortForward(ctx context.Context, _, _, _ uuid.UUID) ([]*annotationdom.PageAnnotation, error) {
	s.record(ctx, "port-forward")
	return nil, nil
}

func (s *scopeRecordingAnnotationSvc) SearchInProject(ctx context.Context, _ uuid.UUID, _ annotationdom.SearchFilter) ([]*annotationdom.PageAnnotation, bool, error) {
	s.record(ctx, "search")
	return nil, false, nil
}

func TestAnnotationLists_AttachScopeForTheRepository(t *testing.T) {
	userID, projectID, envID, pfID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	onlyOne := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{"a1"}}
	base := "/projects/" + projectID.String()
	paths := map[string]string{
		"page":         base + "/environments/" + envID.String() + "/port-forwards/" + pfID.String() + "/annotations/?page_path=/x",
		"port-forward": base + "/environments/" + envID.String() + "/port-forwards/" + pfID.String() + "/annotations/",
		"search":       base + "/annotations/",
	}
	for call, path := range paths {
		for _, c := range []struct {
			name       string
			scoper     *fakeScoper
			wantStatus int
			wantCalled bool
			wantNode   *iam.Node
		}{
			{"scope is handed to the service", &fakeScoper{node: onlyOne}, http.StatusOK, true, onlyOne},
			{"deny-all scope is handed over too", &fakeScoper{node: iam.False()}, http.StatusOK, true, iam.False()},
			{"authorizer error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false, nil},
		} {
			t.Run(call+"/"+c.name, func(t *testing.T) {
				svc := &scopeRecordingAnnotationSvc{}
				h := handler.NewAnnotationHandler(svc).WithAnnotationListScoper(c.scoper)
				r := chi.NewRouter()
				r.Use(claimsMiddleware(userID.String()))
				r.Get("/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/", h.List)
				r.Get("/projects/{projectId}/annotations/", h.SearchInProject)

				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
				if rec.Code != c.wantStatus {
					t.Fatalf("status = %d, want %d: %s", rec.Code, c.wantStatus, rec.Body)
				}
				if called := len(svc.calls) > 0; called != c.wantCalled {
					t.Fatalf("service called = %v, want %v", called, c.wantCalled)
				}
				if c.scoper.gotAction != "annotations:read" || c.scoper.gotKind != "annotation" ||
					c.scoper.gotProject != projectID.String() || c.scoper.gotPrincipal != iam.User(userID.String()) {
					t.Fatalf("scoper asked %+v", c.scoper)
				}
				if c.wantCalled {
					if svc.calls[0] != call {
						t.Fatalf("service call = %v, want %s", svc.calls, call)
					}
					if !svc.hasIt || svc.scope != c.wantNode {
						t.Fatalf("service saw scope %+v (attached=%v)", svc.scope, svc.hasIt)
					}
				}
			})
		}
	}
}

func TestAnnotationLists_WithoutScoperLeaveContextUnscoped(t *testing.T) {
	svc := &scopeRecordingAnnotationSvc{}
	h := handler.NewAnnotationHandler(svc)
	r := chi.NewRouter()
	r.Get("/projects/{projectId}/annotations/", h.SearchInProject)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/projects/"+uuid.NewString()+"/annotations/", nil))
	if rec.Code != http.StatusOK || svc.hasIt {
		t.Fatalf("status %d, scope attached = %v", rec.Code, svc.hasIt)
	}
}

// taskFromAnnotationSvc records what the handler asks for.
type taskFromAnnotationSvc struct {
	annotationdom.Service
	in annotationdom.CreateTaskFromAnnotationInput
}

func (s *taskFromAnnotationSvc) CreateTaskFromAnnotation(_ context.Context, _, _, _, _ uuid.UUID, in annotationdom.CreateTaskFromAnnotationInput) (*annotationdom.PageAnnotation, error) {
	s.in = in
	return &annotationdom.PageAnnotation{ID: uuid.New()}, nil
}

// A task's reporter is a project member, but the activity log looks the author
// up by account.
func TestCreateTaskFromAnnotation_PassesMemberAndAccount(t *testing.T) {
	account, member, projectID := uuid.New(), uuid.New(), uuid.New()
	svc := &taskFromAnnotationSvc{}
	h := handler.NewAnnotationHandler(svc).WithMemberRepo(&fakeMemberRepo{
		findMember: func(_ context.Context, _, accountID uuid.UUID) (*projectdom.ProjectMember, error) {
			if accountID != account {
				return nil, projectdom.ErrMemberNotFound
			}
			return &projectdom.ProjectMember{ID: member}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(account.String()))
	r.Post("/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/create-task", h.CreateTask)
	path := "/projects/" + projectID.String() + "/environments/" + uuid.NewString() + "/port-forwards/" + uuid.NewString() + "/annotations/" + uuid.NewString() + "/create-task"

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(`{}`)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if svc.in.ReporterID != member || svc.in.ActorID != account {
		t.Fatalf("reporter = %s, actor = %s; want member %s and account %s", svc.in.ReporterID, svc.in.ActorID, member, account)
	}
}

// scopeRecordingViewSvc records the task scope ListTaskPositions is called with.
type scopeRecordingViewSvc struct {
	sprintdom.ViewService
	called bool
	scope  *iam.Node
	hasIt  bool
}

func (s *scopeRecordingViewSvc) ListTaskPositions(ctx context.Context, _, _ uuid.UUID) ([]*sprintdom.ViewTaskPosition, error) {
	s.called = true
	s.scope, s.hasIt = iam.ScopeFrom(ctx, "task")
	return nil, nil
}

func TestListTaskPositions_AttachesTaskScopeForTheRepository(t *testing.T) {
	userID, projectID, viewID := uuid.New(), uuid.New(), uuid.New()
	onlyS5 := &iam.Node{Kind: iam.NodeCond, Key: "task.sprint_id", Op: "In", Values: iam.ValueList{"s5"}}
	for _, c := range []struct {
		name       string
		scoper     *fakeScoper
		wantStatus int
		wantCalled bool
		wantNode   *iam.Node
	}{
		{"scope is handed to the service", &fakeScoper{node: onlyS5}, http.StatusOK, true, onlyS5},
		{"deny-all scope is handed over too", &fakeScoper{node: iam.False()}, http.StatusOK, true, iam.False()},
		{"authorizer error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc := &scopeRecordingViewSvc{}
			h := handler.NewViewHandler(svc).WithViewListScoper(c.scoper)
			r := chi.NewRouter()
			r.Use(claimsMiddleware(userID.String()))
			r.Get("/projects/{projectId}/views/{viewId}/task-positions", h.ListTaskPositions)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/projects/"+projectID.String()+"/views/"+viewID.String()+"/task-positions", nil))
			if rec.Code != c.wantStatus || svc.called != c.wantCalled {
				t.Fatalf("status = %d (want %d), service called = %v (want %v): %s", rec.Code, c.wantStatus, svc.called, c.wantCalled, rec.Body)
			}
			// The positions name tasks, so the TASK read scope applies, not the view's.
			if c.scoper.gotAction != "tasks:read" || c.scoper.gotKind != "task" || c.scoper.gotProject != projectID.String() {
				t.Fatalf("scoper asked %+v", c.scoper)
			}
			if c.wantCalled && (!svc.hasIt || svc.scope != c.wantNode) {
				t.Fatalf("service saw scope %+v (attached=%v)", svc.scope, svc.hasIt)
			}
		})
	}
}

// scopeRecordingTaskSvc records the task scope ListDistinctTags is called with.
type scopeRecordingTaskSvc struct {
	taskdom.Service
	called bool
	scope  *iam.Node
	hasIt  bool
}

func (s *scopeRecordingTaskSvc) ListDistinctTags(ctx context.Context, _ uuid.UUID) ([]string, error) {
	s.called = true
	s.scope, s.hasIt = iam.ScopeFrom(ctx, "task")
	return nil, nil
}

func TestListTags_AttachesTaskScopeForTheRepository(t *testing.T) {
	userID, projectID := uuid.New(), uuid.New()
	onlyS5 := &iam.Node{Kind: iam.NodeCond, Key: "task.sprint_id", Op: "In", Values: iam.ValueList{"s5"}}
	for _, c := range []struct {
		name       string
		scoper     *fakeScoper
		wantStatus int
		wantCalled bool
		wantNode   *iam.Node
	}{
		{"scope is handed to the service", &fakeScoper{node: onlyS5}, http.StatusOK, true, onlyS5},
		{"deny-all scope is handed over too", &fakeScoper{node: iam.False()}, http.StatusOK, true, iam.False()},
		{"authorizer error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc := &scopeRecordingTaskSvc{}
			h := handler.NewTaskHandler(svc, nil, nil, handler.WithTaskListScoper(c.scoper))
			r := chi.NewRouter()
			r.Use(claimsMiddleware(userID.String()))
			r.Get("/projects/{projectId}/tasks/tags", h.ListTags)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/projects/"+projectID.String()+"/tasks/tags", nil))
			if rec.Code != c.wantStatus || svc.called != c.wantCalled {
				t.Fatalf("status = %d (want %d), service called = %v (want %v): %s", rec.Code, c.wantStatus, svc.called, c.wantCalled, rec.Body)
			}
			if c.scoper.gotAction != "tasks:read" || c.scoper.gotKind != "task" || c.scoper.gotProject != projectID.String() {
				t.Fatalf("scoper asked %+v", c.scoper)
			}
			if c.wantCalled && (!svc.hasIt || svc.scope != c.wantNode) {
				t.Fatalf("service saw scope %+v (attached=%v)", svc.scope, svc.hasIt)
			}
		})
	}
}

// fakeProjectsScoper answers ListScopes per kind from fixed maps and errors.
type fakeProjectsScoper struct {
	byKind map[string]map[string]*iam.Node
	errs   map[string]error
	calls  map[string]projectsScopeCall
}

type projectsScopeCall struct {
	action    string
	projects  []string
	principal iam.Principal
}

func (f *fakeProjectsScoper) ListScopes(_ context.Context, p iam.Principal, action string, projectIDs []string, kind string) (map[string]*iam.Node, error) {
	if f.calls == nil {
		f.calls = map[string]projectsScopeCall{}
	}
	f.calls[kind] = projectsScopeCall{action, projectIDs, p}
	return f.byKind[kind], f.errs[kind]
}

// Both counts of the workspace stats run under the caller's per-project
// scopes: open tasks under tasks:read, agents under agents:read.
func TestGetWorkspaceStats_CountsRunUnderThePerProjectScopes(t *testing.T) {
	proj1, proj2 := uuid.New(), uuid.New()
	onlyS5 := &iam.Node{Kind: iam.NodeCond, Key: "task.sprint_id", Op: "In", Values: iam.ValueList{"s5"}}
	onlyA1 := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{"a1"}}
	type result struct {
		code int
		// seen holds the scopes each count that ran saw, by kind; nil when
		// none were attached.
		seen map[string]map[string]*iam.Node
	}
	run := func(scoper *fakeProjectsScoper) result {
		var mu sync.Mutex
		res := result{seen: map[string]map[string]*iam.Node{}}
		record := func(ctx context.Context, kind string) {
			scopes, _ := iam.ProjectScopesFrom(ctx, kind)
			mu.Lock()
			defer mu.Unlock()
			res.seen[kind] = scopes
		}
		projectSvc := &mockProjectSvc{
			list: func(_ context.Context, _, _ int) ([]*projectdom.Project, int64, error) {
				return []*projectdom.Project{{ID: proj1}, {ID: proj2}}, 2, nil
			},
			countDistinctAgents: func(ctx context.Context, _ []uuid.UUID) (int64, error) {
				record(ctx, "agent")
				return 0, nil
			},
		}
		taskSvc := &mockTaskStatsSvc{countOpenTasksByProjects: func(ctx context.Context, _ []uuid.UUID) (int64, error) {
			record(ctx, "task")
			return 3, nil
		}}
		opts := []handler.ProjectHandlerOption{handler.WithProjectStatsServices(taskSvc, &mockUserStatsSvc{countUsers: func(context.Context) (int64, error) { return 1, nil }})}
		if scoper != nil {
			opts = append(opts, handler.WithProjectsScoper(scoper))
		}
		r := chi.NewRouter()
		r.Use(adminClaimsMiddleware())
		r.Get("/projects/workspace-stats", handler.NewProjectHandler(projectSvc, adminAuthorizer(), opts...).GetWorkspaceStats)
		res.code = do(t, r, http.MethodGet, "/projects/workspace-stats", nil).Code
		return res
	}

	t.Run("each project's scope reaches the counts", func(t *testing.T) {
		scoper := &fakeProjectsScoper{byKind: map[string]map[string]*iam.Node{
			"task":  {proj1.String(): onlyS5, proj2.String(): iam.False()},
			"agent": {proj1.String(): iam.False(), proj2.String(): onlyA1},
		}}
		res := run(scoper)
		if res.code != http.StatusOK || !reflect.DeepEqual(res.seen, scoper.byKind) {
			t.Fatalf("status %d, counts saw scopes %+v", res.code, res.seen)
		}
		for kind, action := range map[string]string{"task": "tasks:read", "agent": "agents:read"} {
			c := scoper.calls[kind]
			if c.action != action || len(c.projects) != 2 || c.principal.Type != "user" {
				t.Errorf("scoper asked %+v for %s", c, kind)
			}
		}
	})
	for _, kind := range []string{"task", "agent"} {
		t.Run("a failure scoping by "+kind+" fails closed without counting", func(t *testing.T) {
			res := run(&fakeProjectsScoper{errs: map[string]error{kind: errors.New("db down")}})
			if res.code != http.StatusInternalServerError || len(res.seen) != 0 {
				t.Fatalf("status %d, counts run %v: want 500 and none", res.code, res.seen)
			}
		})
	}
	t.Run("without a scoper the counts are unscoped", func(t *testing.T) {
		res := run(nil)
		if res.code != http.StatusOK || len(res.seen) != 2 || res.seen["task"] != nil || res.seen["agent"] != nil {
			t.Fatalf("status %d, counts saw %v", res.code, res.seen)
		}
	})
}
