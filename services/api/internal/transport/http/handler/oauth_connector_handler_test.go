package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// fakeConnectors is an in-memory ConnectorStore keyed by account.
type fakeConnectors struct {
	grants map[uuid.UUID][]oauthdom.Connector
	err    error
}

func (f *fakeConnectors) ListConnectors(_ context.Context, a uuid.UUID) ([]oauthdom.Connector, error) {
	return f.grants[a], f.err
}

func (f *fakeConnectors) RevokeConnector(_ context.Context, a uuid.UUID, clientID string) ([]uuid.UUID, error) {
	if f.err != nil {
		return nil, f.err
	}
	var agents []uuid.UUID
	keep := f.grants[a][:0:0]
	for _, c := range f.grants[a] {
		if c.ClientID == clientID && c.AgentID != nil {
			agents = append(agents, *c.AgentID)
		}
		if c.ClientID != clientID {
			keep = append(keep, c)
		}
	}
	f.grants[a] = keep
	return agents, nil
}

func connectorsRoute(h *handler.OAuthConnectorHandler, p httpmw.Principal, method, path string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Get("/connectors", h.List)
	r.Delete("/connectors/{clientId}", h.Revoke)
	req := withPrincipal(httptest.NewRequestWithContext(context.Background(), method, path, nil), p)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestOAuthConnectors_ListShowsOnlyTheCallersGrants(t *testing.T) {
	me, other := uuid.New(), uuid.New()
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := &fakeConnectors{grants: map[uuid.UUID][]oauthdom.Connector{
		me: {{ClientID: "claude", ClientName: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"},
			Scopes: []string{"mcp", "offline_access"}, CreatedAt: created}},
		other: {{ClientID: "secret-client", ClientName: "Not yours"}},
	}}
	h := handler.NewOAuthConnectorHandler(store)

	rec := connectorsRoute(h, session(me), http.MethodGet, "/connectors")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 {
		t.Fatalf("data = %v, want the caller's one connector", body.Data)
	}
	c := body.Data[0]
	if c["clientId"] != "claude" || c["clientName"] != "Claude" || c["redirectHost"] != "claude.ai" ||
		c["createdAt"] != "2026-12-01T09:00:00Z" || c["lastUsedAt"] != nil {
		t.Errorf("connector = %v", c)
	}
	if got, _ := c["scopes"].([]any); len(got) != 2 {
		t.Errorf("scopes = %v", c["scopes"])
	}
}

func TestOAuthConnectors_ListIsAnEmptyArrayNotNull(t *testing.T) {
	h := handler.NewOAuthConnectorHandler(&fakeConnectors{})
	rec := connectorsRoute(h, session(uuid.New()), http.MethodGet, "/connectors")
	var body struct {
		Data []any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Data == nil {
		t.Fatalf("body = %s, want data: []", rec.Body)
	}
}

func TestOAuthConnectors_DeleteIs204AndIdempotentAndScopedToTheCaller(t *testing.T) {
	me, other := uuid.New(), uuid.New()
	store := &fakeConnectors{grants: map[uuid.UUID][]oauthdom.Connector{
		me:    {{ClientID: "claude"}},
		other: {{ClientID: "claude"}},
	}}
	h := handler.NewOAuthConnectorHandler(store)

	for i := 1; i <= 2; i++ {
		if rec := connectorsRoute(h, session(me), http.MethodDelete, "/connectors/claude"); rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE #%d = %d %s, want 204", i, rec.Code, rec.Body)
		}
	}
	if len(store.grants[me]) != 0 {
		t.Error("the caller's grant was not revoked")
	}
	if len(store.grants[other]) != 1 {
		t.Error("another user's grant to the same client was revoked")
	}
}

func TestOAuthConnectors_OnlyAHumanSessionMayUseThem(t *testing.T) {
	id := uuid.New()
	store := &fakeConnectors{grants: map[uuid.UUID][]oauthdom.Connector{id: {{ClientID: "claude"}}}}
	h := handler.NewOAuthConnectorHandler(store)
	for name, p := range map[string]httpmw.Principal{
		"api key":       {AccountID: id, Kind: accountdom.KindUser, Method: httpmw.MethodAPIKey},
		"oauth token":   {AccountID: id, Kind: accountdom.KindUser, Method: httpmw.MethodOAuth},
		"agent session": {AccountID: id, Kind: accountdom.KindAgent, Method: httpmw.MethodSession},
	} {
		for _, req := range [][2]string{{http.MethodGet, "/connectors"}, {http.MethodDelete, "/connectors/claude"}} {
			if rec := connectorsRoute(h, p, req[0], req[1]); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", name, req[0], req[1], rec.Code)
			}
		}
	}
	if len(store.grants[id]) != 1 {
		t.Error("a non-session caller revoked a grant")
	}
}

func TestOAuthConnectors_StoreFailureIs500WithoutDetail(t *testing.T) {
	h := handler.NewOAuthConnectorHandler(&fakeConnectors{err: errors.New("pq: secret detail")})
	for _, req := range [][2]string{{http.MethodGet, "/connectors"}, {http.MethodDelete, "/connectors/claude"}} {
		rec := connectorsRoute(h, session(uuid.New()), req[0], req[1])
		if rec.Code != http.StatusInternalServerError || rec.Body.Len() == 0 || strings.Contains(rec.Body.String(), "secret detail") {
			t.Errorf("%s = %d %s, want a generic 500", req[0], rec.Code, rec.Body)
		}
	}
}

// An agent grant is listed with its agent, and revoking it also ends the
// agent's live bridge connection.
func TestOAuthConnectors_AgentGrant(t *testing.T) {
	me, agentID := uuid.New(), uuid.New()
	store := &fakeConnectors{grants: map[uuid.UUID][]oauthdom.Connector{
		me: {{ClientID: "cli", ClientName: "Paca CLI on laptop", AgentID: &agentID, AgentName: "Builder", CreatedAt: time.Now()}},
	}}
	var disconnected []uuid.UUID
	h := handler.NewOAuthConnectorHandler(store).WithAgentDisconnect(func(id uuid.UUID) { disconnected = append(disconnected, id) })

	rec := connectorsRoute(h, session(me), http.MethodGet, "/connectors")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"agentName":"Builder"`) ||
		!strings.Contains(rec.Body.String(), `"agentId":"`+agentID.String()+`"`) {
		t.Fatalf("list: status = %d, body %s", rec.Code, rec.Body)
	}

	if rec := connectorsRoute(h, session(me), http.MethodDelete, "/connectors/cli"); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: status = %d, body %s", rec.Code, rec.Body)
	}
	if len(disconnected) != 1 || disconnected[0] != agentID {
		t.Errorf("disconnected %v, want %s", disconnected, agentID)
	}
}
