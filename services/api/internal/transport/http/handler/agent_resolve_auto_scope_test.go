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

func (s *scopeRecordingAgentSvc) ListAllGlobalAgents(ctx context.Context) ([]*agentdom.Agent, error) {
	return s.ListAllAgents(ctx, uuid.Nil, agentdom.AgentScopeGlobal)
}

func (s *scopeRecordingAgentSvc) ListGlobalConversations(ctx context.Context, _ uuid.UUID, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
	_, _ = s.ListAllAgents(ctx, uuid.Nil, "")
	return nil, false, nil
}

// The two collection routes of global chat have no agent in the URL, so the
// caller's scope over the platform agents must reach the query.
func TestGlobalChatCollections_AttachThePlatformAgentScope(t *testing.T) {
	userID, allowedID := uuid.New(), uuid.New()
	onlyAllowed := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{allowedID.String()}}
	routes := []struct {
		method, path, body string
		action             iam.Action
		noneStatus         int // the answer when the scope allows no agent
	}{
		{http.MethodPost, "/agents/resolve-auto", `{"message":"help"}`, iam.ActionConversationsWrite, http.StatusNotFound},
		{http.MethodGet, "/agents/conversations", "", iam.ActionConversationsRead, http.StatusOK},
	}
	for _, rt := range routes {
		for _, c := range []struct {
			name       string
			scoper     *fakeScoper
			wantStatus int
			wantCalled bool
		}{
			{"restricted scope", &fakeScoper{node: onlyAllowed}, http.StatusOK, true},
			{"deny-all scope", &fakeScoper{node: iam.False()}, rt.noneStatus, true},
			{"scoper error fails closed before querying", &fakeScoper{err: errors.New("db down")}, http.StatusInternalServerError, false},
		} {
			t.Run(rt.path+"/"+c.name, func(t *testing.T) {
				svc := &scopeRecordingAgentSvc{agents: []*agentdom.Agent{{ID: allowedID, Name: "Helper", Handle: "helper", TriggerChatMessage: true}}}
				r := chi.NewRouter()
				r.Use(claimsMiddleware(userID.String()))
				r.Post("/agents/resolve-auto", handler.NewAgentHandler(svc, "", "", "").WithListScoper(c.scoper).ResolveGlobalAutoAgent)
				r.Get("/agents/conversations", handler.NewConversationHandler(svc).WithConversationListScoper(c.scoper).ListGlobalConversations)
				req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.path, strings.NewReader(rt.body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != c.wantStatus || svc.called != c.wantCalled {
					t.Fatalf("status = %d, queried = %v, want %d, %v: %s", rec.Code, svc.called, c.wantStatus, c.wantCalled, rec.Body)
				}
				if s := c.scoper; s.gotAction != string(rt.action) || s.gotKind != "agent" || s.gotProject != "" || s.gotPrincipal != iam.User(userID.String()) {
					t.Fatalf("unexpected scoper query: %+v", s)
				}
				if c.wantCalled && (!svc.hasIt || svc.scope != c.scoper.node) {
					t.Fatalf("the query saw scope %+v (attached=%v), want %+v", svc.scope, svc.hasIt, c.scoper.node)
				}
			})
		}
	}
}

func (s *scopeRecordingAgentSvc) ListGlobalAgents(ctx context.Context, _ agentdom.AgentFilter, _ *string, _ int) ([]*agentdom.Agent, bool, error) {
	agents, err := s.ListAllAgents(ctx, uuid.Nil, agentdom.AgentScopeGlobal)
	return agents, false, err
}

// GET /agents lists every global agent unless chattable=true asks for the ones
// the caller may chat with.
func TestListChattableAgents_ChattableAttachesTheScope(t *testing.T) {
	for _, c := range []struct {
		query      string
		err        error
		wantStatus int
		wantCalled bool
		wantScoped bool
	}{
		{"", nil, http.StatusOK, true, false},
		{"?chattable=false", nil, http.StatusOK, true, false},
		{"?chattable=true", nil, http.StatusOK, true, true},
		{"?chattable=maybe", nil, http.StatusBadRequest, false, false},
		{"?chattable=true", errors.New("db down"), http.StatusInternalServerError, false, false},
	} {
		// A caller who may chat with no agent.
		scoper := &fakeScoper{node: iam.False(), err: c.err}
		svc := &scopeRecordingAgentSvc{agents: []*agentdom.Agent{{ID: uuid.New(), Name: "Helper"}}}
		r := chi.NewRouter()
		r.Use(claimsMiddleware(uuid.NewString()))
		r.Get("/agents", handler.NewAgentHandler(svc, "", "", "").WithListScoper(scoper).ListChattableAgents)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/agents"+c.query, nil))

		if rec.Code != c.wantStatus || svc.called != c.wantCalled || svc.hasIt != c.wantScoped {
			t.Errorf("%q: status %d, queried %v, scoped %v; want %d, %v, %v", c.query, rec.Code, svc.called, svc.hasIt, c.wantStatus, c.wantCalled, c.wantScoped)
		}
		if c.wantScoped && (scoper.gotAction != string(iam.ActionConversationsWrite) || scoper.gotKind != "agent") {
			t.Errorf("%q: scoped by %s on %s", c.query, scoper.gotAction, scoper.gotKind)
		}
		if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"items":[]`) != c.wantScoped {
			t.Errorf("%q: unexpected items: %s", c.query, rec.Body)
		}
	}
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
