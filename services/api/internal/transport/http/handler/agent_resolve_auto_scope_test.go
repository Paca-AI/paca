package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

type scopeRecordingAgentSvc struct {
	agentdom.Service
	called bool
	scope  *iam.Node
	hasIt  bool
	agents []*agentdom.Agent
}

func (s *scopeRecordingAgentSvc) ListAllAgents(ctx context.Context, _ uuid.UUID, _ agentdom.AgentScope) ([]*agentdom.Agent, error) {
	s.called = true
	s.scope, s.hasIt = iam.ScopeFrom(ctx, "agent")
	if s.hasIt && s.scope == iam.False() {
		return nil, nil
	}
	return s.agents, nil
}

func TestResolveAutoAgent_AttachesScopeForTheRepository(t *testing.T) {
	userID, projectID, allowedID := uuid.New(), uuid.New(), uuid.New()
	onlyAllowed := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{allowedID.String()}}

	for _, c := range []struct {
		name       string
		scoper     *fakeScoper
		wantStatus int
		wantCalled bool
		wantNode   *iam.Node
	}{
		{"restricted scope is handed to ListAllAgents", &fakeScoper{node: onlyAllowed}, http.StatusOK, true, onlyAllowed},
		{"deny-all scope yields 404 when no agents remain", &fakeScoper{node: iam.False()}, http.StatusNotFound, true, iam.False()},
		{"scoper error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc := &scopeRecordingAgentSvc{
				agents: []*agentdom.Agent{{ID: allowedID, Name: "Helper", Handle: "helper", TriggerChatMessage: true}},
			}
			h := handler.NewAgentHandler(svc, "", "", "").WithListScoper(c.scoper)
			r := chi.NewRouter()
			r.Use(claimsMiddleware(userID.String()))
			r.Post("/projects/{projectId}/agents/resolve-auto", h.ResolveAutoAgent)

			req := httptest.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/projects/"+projectID.String()+"/agents/resolve-auto",
				strings.NewReader(`{"message":"help me debug this"}`),
			)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, c.wantStatus, rec.Body)
			}
			if svc.called != c.wantCalled {
				t.Fatalf("ListAllAgents called = %v, want %v", svc.called, c.wantCalled)
			}
			if c.scoper.gotAction != string(iam.ActionConversationsWrite) ||
				c.scoper.gotKind != "agent" ||
				c.scoper.gotProject != projectID.String() ||
				c.scoper.gotPrincipal != iam.User(userID.String()) {
				t.Fatalf("unexpected scoper query: %+v", c.scoper)
			}
			if c.wantCalled && (!svc.hasIt || svc.scope != c.wantNode) {
				t.Fatalf("ListAllAgents saw scope %+v (attached=%v), want %+v", svc.scope, svc.hasIt, c.wantNode)
			}
		})
	}
}
