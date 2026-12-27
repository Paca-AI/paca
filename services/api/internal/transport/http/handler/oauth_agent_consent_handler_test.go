package handler_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ory/fosite"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

type fakeConsentAgents struct {
	project map[uuid.UUID]*agentdom.Agent // by agent id, in projectID
	global  map[uuid.UUID]*agentdom.Agent
	inside  uuid.UUID // the project of `project`
}

func (f fakeConsentAgents) GetAgent(_ context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f.project[agentID]; ok && projectID == f.inside {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

func (f fakeConsentAgents) GetGlobalAgent(_ context.Context, agentID uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f.global[agentID]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

type agentConsentFx struct {
	router               chi.Router
	provider             fosite.OAuth2Provider
	project              uuid.UUID
	projectAgent, global uuid.UUID
	llmAgent             uuid.UUID
}

func newAgentConsentFx(t *testing.T) *agentConsentFx {
	t.Helper()
	fx := &agentConsentFx{project: uuid.New(), projectAgent: uuid.New(), global: uuid.New(), llmAgent: uuid.New()}
	_, p := newTestOAuthProvider(t)
	fx.provider = p
	clients := fakeClientReader{map[string]*oauthdom.Client{
		"cli": {ID: "cli", Name: "Paca CLI", RedirectURIs: []string{"http://127.0.0.1/cb"}},
	}}
	agents := fakeConsentAgents{
		inside: fx.project,
		project: map[uuid.UUID]*agentdom.Agent{
			fx.projectAgent: {ID: fx.projectAgent, Name: "Builder", Handle: "builder", AgentType: agentdom.AgentTypeACP},
			fx.llmAgent:     {ID: fx.llmAgent, Name: "Cloud", AgentType: "llm"},
		},
		global: map[uuid.UUID]*agentdom.Agent{
			fx.global: {ID: fx.global, Name: "Ops", AgentType: agentdom.AgentTypeACP},
		},
	}
	h := handler.NewOAuthConsentHandler(p, clients, authzPublicURL).WithAgents(agents)
	r := chi.NewRouter()
	r.Get("/oauth/consent", h.Show)
	r.Post("/oauth/consent", h.Decide)
	r.Get("/admin/agents/{agentId}/oauth-consent", h.ShowAgent)
	r.Post("/admin/agents/{agentId}/oauth-consent", h.DecideAgent)
	r.Get("/projects/{projectId}/agents/{agentId}/oauth-consent", h.ShowAgent)
	r.Post("/projects/{projectId}/agents/{agentId}/oauth-consent", h.DecideAgent)
	fx.router = r
	return fx
}

func agentQuery(agentID uuid.UUID, projectID *uuid.UUID) string {
	return authzQuery(func(q url.Values) {
		q.Set("client_id", "cli")
		q.Set("redirect_uri", "http://127.0.0.1:5555/cb")
		q.Set("scope", "agent offline_access")
		q.Set("agent_id", agentID.String())
		if projectID != nil {
			q.Set("project_id", projectID.String())
		}
	}).Encode()
}

func (fx *agentConsentFx) do(method, path string, p httpmw.Principal, body string) *httptest.ResponseRecorder {
	req := withPrincipal(httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body)), p)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	fx.router.ServeHTTP(rec, req)
	return rec
}

func TestAgentConsent_ShowNamesTheAgent(t *testing.T) {
	fx := newAgentConsentFx(t)
	path := "/projects/" + fx.project.String() + "/agents/" + fx.projectAgent.String() + "/oauth-consent?"
	rec := fx.do(http.MethodGet, path+agentQuery(fx.projectAgent, &fx.project), session(uuid.New()), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	agent, _ := data(t, rec)["agent"].(map[string]any)
	if agent["id"] != fx.projectAgent.String() || agent["name"] != "Builder" || agent["handle"] != "builder" {
		t.Errorf("agent = %v", agent)
	}
}

// The approved code is for the agent, and records who approved it.
func TestAgentConsent_ApproveIssuesACodeForTheAgent(t *testing.T) {
	fx := newAgentConsentFx(t)
	user := uuid.New()
	for name, tc := range map[string]struct {
		path  string
		agent uuid.UUID
		query string
	}{
		"project agent": {"/projects/" + fx.project.String() + "/agents/" + fx.projectAgent.String(), fx.projectAgent, agentQuery(fx.projectAgent, &fx.project)},
		"global agent":  {"/admin/agents/" + fx.global.String(), fx.global, agentQuery(fx.global, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			rec := fx.do(http.MethodPost, tc.path+"/oauth-consent", session(user), decisionBody(tc.query, true))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
			}
			to, err := url.Parse(data(t, rec)["redirectTo"].(string))
			if err != nil || to.Query().Get("code") == "" {
				t.Fatalf("redirect = %v, %v", to, err)
			}
			form := url.Values{
				"grant_type": {"authorization_code"}, "client_id": {"cli"}, "code": {to.Query().Get("code")},
				"redirect_uri": {"http://127.0.0.1:5555/cb"}, "code_verifier": {authzVerifier},
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			ar, err := fx.provider.NewAccessRequest(t.Context(), req, &fosite.DefaultSession{})
			if err != nil {
				t.Fatalf("redeem: %v", fosite.ErrorToRFC6749Error(err).GetDescription())
			}
			sess := ar.GetSession().(*fosite.DefaultSession)
			if sess.Subject != tc.agent.String() || sess.Extra[oauthsvc.GrantedByExtra] != user.String() {
				t.Errorf("subject = %s, extra = %v", sess.Subject, sess.Extra)
			}
		})
	}
}

// Each route only grants the agent in its own path, because that is what the
// router checked the caller's permissions on.
func TestAgentConsent_RefusesWhatTheRouteDidNotAuthorize(t *testing.T) {
	fx := newAgentConsentFx(t)
	other := uuid.New()
	projectPath := "/projects/" + fx.project.String() + "/agents/" + fx.projectAgent.String() + "/oauth-consent"
	globalPath := "/admin/agents/" + fx.global.String() + "/oauth-consent"
	userRequest := authzQuery(nil).Encode()
	cases := map[string]struct{ path, query string }{
		"another agent in the query":    {projectPath, agentQuery(other, &fx.project)},
		"another project in the query":  {projectPath, agentQuery(fx.projectAgent, &other)},
		"no project in the query":       {projectPath, agentQuery(fx.projectAgent, nil)},
		"a project on the global route": {globalPath, agentQuery(fx.global, &fx.project)},
		"a user request":                {projectPath, userRequest},
		"an agent that is not ACP":      {"/projects/" + fx.project.String() + "/agents/" + fx.llmAgent.String() + "/oauth-consent", agentQuery(fx.llmAgent, &fx.project)},
		"a project agent as global":     {"/admin/agents/" + fx.projectAgent.String() + "/oauth-consent", agentQuery(fx.projectAgent, nil)},
		"agent and user scope together": {globalPath, strings.Replace(agentQuery(fx.global, nil), "scope=agent", "scope=agent+mcp", 1)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, rec := range []*httptest.ResponseRecorder{
				fx.do(http.MethodGet, tc.path+"?"+tc.query, session(uuid.New()), ""),
				fx.do(http.MethodPost, tc.path, session(uuid.New()), decisionBody(tc.query, true)),
			} {
				if rec.Code < 400 || strings.Contains(rec.Body.String(), "redirectTo") {
					t.Errorf("status = %d, body %s", rec.Code, rec.Body)
				}
			}
		})
	}
}

// The user consent route never grants an agent, but can turn one down.
func TestAgentConsent_TheUserRouteOnlyDenies(t *testing.T) {
	fx := newAgentConsentFx(t)
	query := agentQuery(fx.global, nil)
	if rec := fx.do(http.MethodGet, "/oauth/consent?"+query, session(uuid.New()), ""); rec.Code != http.StatusBadRequest {
		t.Errorf("GET status = %d, want 400", rec.Code)
	}
	rec := fx.do(http.MethodPost, "/oauth/consent", session(uuid.New()), decisionBody(query, true))
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "redirectTo") {
		t.Fatalf("approve: status = %d, body %s", rec.Code, rec.Body)
	}
	rec = fx.do(http.MethodPost, "/oauth/consent", session(uuid.New()), decisionBody(query, false))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Fatalf("deny: status = %d, body %s", rec.Code, rec.Body)
	}
}
