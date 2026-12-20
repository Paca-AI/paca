package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

type scopeRecordingAutomationSvc struct {
	automationdom.Service
	called bool
	scope  *iam.Node
	hasIt  bool
}

func (s *scopeRecordingAutomationSvc) DependencyMap(ctx context.Context, _ uuid.UUID) ([]automationdom.DependencyMapEntry, error) {
	s.called = true
	s.scope, s.hasIt = iam.ScopeFrom(ctx, "workflow")
	return nil, nil
}

func TestGetAutomationDependencyMap_AttachesWorkflowScope(t *testing.T) {
	userID, projectID := uuid.New(), uuid.New()
	onlyOne := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{"wf1"}}

	cases := []struct {
		name       string
		scoper     *fakeScoper
		wantStatus int
		wantCalled bool
		wantNode   *iam.Node
	}{
		{"workflow scope is handed to the service", &fakeScoper{node: onlyOne}, http.StatusOK, true, onlyOne},
		{"deny-all workflow scope is handed over too", &fakeScoper{node: iam.False()}, http.StatusOK, true, iam.False()},
		{"authorizer error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &scopeRecordingAutomationSvc{}
			h := handler.NewAutomationHandler(svc).WithAutomationListScoper(tc.scoper)
			r := chi.NewRouter()
			r.Use(claimsMiddleware(userID.String()))
			r.Get("/projects/{projectId}/automation-dependency-map", h.GetAutomationDependencyMap)

			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
				"/projects/"+projectID.String()+"/automation-dependency-map", nil)
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body)
			}
			if svc.called != tc.wantCalled {
				t.Fatalf("service called = %v, want %v", svc.called, tc.wantCalled)
			}
			if tc.scoper.gotAction != "workflows:read" || tc.scoper.gotKind != "workflow" ||
				tc.scoper.gotProject != projectID.String() || tc.scoper.gotPrincipal != iam.User(userID.String()) {
				t.Fatalf("scoper asked %+v", tc.scoper)
			}
			if tc.wantCalled && (!svc.hasIt || svc.scope != tc.wantNode) {
				t.Fatalf("service saw scope %+v (attached=%v), want %+v", svc.scope, svc.hasIt, tc.wantNode)
			}
		})
	}
}

func TestGetAutomationDependencyMap_WithoutScoperLeavesContextUnscoped(t *testing.T) {
	svc := &scopeRecordingAutomationSvc{}
	h := handler.NewAutomationHandler(svc)
	r := chi.NewRouter()
	r.Get("/projects/{projectId}/automation-dependency-map", h.GetAutomationDependencyMap)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/projects/"+uuid.NewString()+"/automation-dependency-map", nil)
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !svc.called || svc.hasIt {
		t.Fatalf("status=%d called=%v scopeAttached=%v", rec.Code, svc.called, svc.hasIt)
	}
}
