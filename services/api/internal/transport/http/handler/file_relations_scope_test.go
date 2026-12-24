package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	filedom "github.com/Paca-AI/api/internal/domain/file"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

type scopeRecordingFileSvc struct {
	filedom.Service
	called   bool
	docNode  *iam.Node
	hasDoc   bool
	taskNode *iam.Node
	hasTask  bool
}

func (s *scopeRecordingFileSvc) Relations(ctx context.Context, _ filedom.Scope, _, _ uuid.UUID) (*filedom.Relations, error) {
	s.called = true
	s.docNode, s.hasDoc = iam.ScopeFrom(ctx, "doc")
	s.taskNode, s.hasTask = iam.ScopeFrom(ctx, "task")
	return &filedom.Relations{Documents: []filedom.DocRef{}}, nil
}

type kindScoper struct {
	nodes map[string]*iam.Node
	errs  map[string]error
	calls map[string]struct {
		principal iam.Principal
		action    string
		project   string
	}
}

func (s *kindScoper) ListScope(_ context.Context, p iam.Principal, action, projectID, kind string) (*iam.Node, error) {
	if s.calls == nil {
		s.calls = make(map[string]struct {
			principal iam.Principal
			action    string
			project   string
		})
	}
	s.calls[kind] = struct {
		principal iam.Principal
		action    string
		project   string
	}{principal: p, action: action, project: projectID}
	if err := s.errs[kind]; err != nil {
		return nil, err
	}
	return s.nodes[kind], nil
}

func (s *kindScoper) ListPlatformScope(ctx context.Context, p iam.Principal, action, kind string) (*iam.Node, error) {
	return s.ListScope(ctx, p, action, "", kind)
}

func (s *kindScoper) ListScopes(_ context.Context, _ iam.Principal, _ string, _ []string, _ string) (map[string]*iam.Node, error) {
	return nil, nil
}

func TestFileRelations_AttachesDocAndTaskScopes(t *testing.T) {
	userID, projectID, nodeID := uuid.New(), uuid.New(), uuid.New()
	onlyDoc := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{"d1"}}
	onlyTask := &iam.Node{Kind: iam.NodeCond, Key: "task.sprint_id", Op: "In", Values: iam.ValueList{"s1"}}

	cases := []struct {
		name       string
		scoper     *kindScoper
		wantStatus int
		wantCalled bool
		wantDoc    *iam.Node
		wantTask   *iam.Node
	}{
		{
			name:       "both doc and task scopes are handed to the service",
			scoper:     &kindScoper{nodes: map[string]*iam.Node{"doc": onlyDoc, "task": onlyTask}},
			wantStatus: http.StatusOK,
			wantCalled: true,
			wantDoc:    onlyDoc,
			wantTask:   onlyTask,
		},
		{
			name:       "deny-all task scope is preserved alongside doc scope",
			scoper:     &kindScoper{nodes: map[string]*iam.Node{"doc": iam.True(), "task": iam.False()}},
			wantStatus: http.StatusOK,
			wantCalled: true,
			wantDoc:    iam.True(),
			wantTask:   iam.False(),
		},
		{
			name: "task scope error fails closed before querying",
			scoper: &kindScoper{
				nodes: map[string]*iam.Node{"doc": iam.True()},
				errs:  map[string]error{"task": errors.New("authorizer down")},
			},
			wantStatus: http.StatusInternalServerError,
			wantCalled: false,
		},
		{
			name: "doc scope error fails closed before querying",
			scoper: &kindScoper{
				errs: map[string]error{"doc": errors.New("authorizer down")},
			},
			wantStatus: http.StatusInternalServerError,
			wantCalled: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &scopeRecordingFileSvc{}
			h := handler.NewFileHandler(svc, nil, nil).WithListScoper(tc.scoper)
			r := chi.NewRouter()
			r.Use(claimsMiddleware(userID.String()))
			r.Get("/projects/{projectId}/files/nodes/{nodeId}/relations", h.Relations)

			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
				"/projects/"+projectID.String()+"/files/nodes/"+nodeID.String()+"/relations", nil)
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body)
			}
			if svc.called != tc.wantCalled {
				t.Fatalf("service called = %v, want %v", svc.called, tc.wantCalled)
			}
			if docCall, ok := tc.scoper.calls["doc"]; !ok || docCall.action != "docs:read" || docCall.project != projectID.String() || docCall.principal != iam.User(userID.String()) {
				t.Fatalf("doc scoper call = %+v (ok=%v)", docCall, ok)
			}
			if tc.scoper.errsHas("doc") {
				return
			}
			if taskCall, ok := tc.scoper.calls["task"]; !ok || taskCall.action != "tasks:read" || taskCall.project != projectID.String() || taskCall.principal != iam.User(userID.String()) {
				t.Fatalf("task scoper call = %+v (ok=%v)", taskCall, ok)
			}
			if tc.wantCalled {
				if !svc.hasDoc || svc.docNode != tc.wantDoc {
					t.Fatalf("doc scope = %+v (attached=%v), want %+v", svc.docNode, svc.hasDoc, tc.wantDoc)
				}
				if !svc.hasTask || svc.taskNode != tc.wantTask {
					t.Fatalf("task scope = %+v (attached=%v), want %+v", svc.taskNode, svc.hasTask, tc.wantTask)
				}
			}
		})
	}
}

func (s *kindScoper) errsHas(kind string) bool {
	return s != nil && s.errs[kind] != nil
}
