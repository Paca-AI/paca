package oauthsvc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

type fakeAgents map[uuid.UUID]*agentdom.Agent

func (f fakeAgents) FindAgentByID(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f[id]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

// agentToken issues an access token of an agent grant approved by approver.
func agentToken(t *testing.T, extra map[string]any) (fosite.OAuth2Provider, string, uuid.UUID) {
	t.Helper()
	p, store := newTestProvider(t, testConfig())
	client := store.Clients["claude"].(*fosite.DefaultOpenIDConnectClient)
	client.Scopes = []string{ScopeAgent, ScopeOfflineAccess}
	q := authorizeQuery(func(q url.Values) { q.Set("scope", "agent offline_access") })
	ar, err := p.NewAuthorizeRequest(t.Context(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ar.GetRequestedScopes() {
		ar.GrantScope(s)
	}
	ar.GrantAudience(testResource)
	agentID := uuid.New()
	resp, err := p.NewAuthorizeResponse(t.Context(), ar, &fosite.DefaultSession{Subject: agentID.String(), Extra: extra})
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := exchange(p, resp.GetCode(), testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	return p, tokens.GetAccessToken(), agentID
}

func TestAuthenticator_AgentGrant(t *testing.T) {
	approver := uuid.New()
	approved := map[string]any{GrantedByExtra: approver.String()}
	acp := func(id uuid.UUID) fakeAgents {
		return fakeAgents{id: {ID: id, AgentType: agentdom.AgentTypeACP}}
	}

	t.Run("acts as the agent", func(t *testing.T) {
		p, at, agentID := agentToken(t, approved)
		a := NewAuthenticator(p, fakeUsers{approver: true}, testPublicURL).WithAgents(acp(agentID))
		id, kind, _, err := a.AuthenticateAccessToken(t.Context(), at)
		if err != nil || id != agentID || kind != accountdom.KindAgent {
			t.Fatalf("got (%v, %v, %v), want agent %v", id, kind, err, agentID)
		}
	})

	for name, tc := range map[string]struct {
		extra  map[string]any
		users  fakeUsers
		agents func(uuid.UUID) fakeAgents
	}{
		"approver gone":       {approved, fakeUsers{}, acp},
		"no approver":         {nil, fakeUsers{approver: true}, acp},
		"agent deleted":       {approved, fakeUsers{approver: true}, func(uuid.UUID) fakeAgents { return fakeAgents{} }},
		"agent no longer ACP": {approved, fakeUsers{approver: true}, func(id uuid.UUID) fakeAgents { return fakeAgents{id: {ID: id, AgentType: "llm"}} }},
	} {
		t.Run(name, func(t *testing.T) {
			p, at, agentID := agentToken(t, tc.extra)
			a := NewAuthenticator(p, tc.users, testPublicURL).WithAgents(tc.agents(agentID))
			if _, _, _, err := a.AuthenticateAccessToken(t.Context(), at); err == nil {
				t.Fatal("accepted")
			}
		})
	}

	t.Run("refused without an agent reader", func(t *testing.T) {
		p, at, agentID := agentToken(t, approved)
		// Even if the agent's id were also a user's.
		a := NewAuthenticator(p, fakeUsers{approver: true, agentID: true}, testPublicURL)
		if _, _, _, err := a.AuthenticateAccessToken(t.Context(), at); err == nil {
			t.Fatal("accepted")
		}
	})
}

func TestCheckAuthorizeRequest_AgentScope(t *testing.T) {
	agentID := uuid.NewString()
	for name, tc := range map[string]struct {
		set  func(url.Values)
		want string // "" when accepted
	}{
		"agent":                 {func(q url.Values) { q.Set("agent_id", agentID) }, ""},
		"agent in a project":    {func(q url.Values) { q.Set("agent_id", agentID); q.Set("project_id", uuid.NewString()) }, ""},
		"no agent_id":           {func(url.Values) {}, "invalid_request"},
		"agent_id not a uuid":   {func(q url.Values) { q.Set("agent_id", "me") }, "invalid_request"},
		"two agent_id":          {func(q url.Values) { q["agent_id"] = []string{agentID, uuid.NewString()} }, "invalid_request"},
		"project_id not a uuid": {func(q url.Values) { q.Set("agent_id", agentID); q.Set("project_id", "x") }, "invalid_request"},
		"with the mcp scope":    {func(q url.Values) { q.Set("agent_id", agentID); q.Set("scope", "agent mcp") }, "invalid_scope"},
	} {
		t.Run(name, func(t *testing.T) {
			p, store := newTestProvider(t, testConfig())
			store.Clients["claude"].(*fosite.DefaultOpenIDConnectClient).Scopes = []string{ScopeAgent, ScopeMCP}
			q := authorizeQuery(func(q url.Values) {
				q.Set("scope", "agent")
				q.Set("resource", testResource)
				tc.set(q)
			})
			ar, err := p.NewAuthorizeRequest(t.Context(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
			if err != nil {
				t.Fatal(err)
			}
			err = CheckAuthorizeRequest(ar, testPublicURL)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			wantRFC6749(t, err, tc.want)
		})
	}
}
