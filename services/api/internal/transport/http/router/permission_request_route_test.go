package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	apikeydom "github.com/Paca-AI/api/internal/domain/apikey"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// The agent that asks for permission can read the API keys on its computer, so
// a key must not answer, whatever its owner may do.
func TestPermissionRequestsAreAnsweredInABrowserSessionOnly(t *testing.T) {
	project, agent, conversation := uuid.New(), uuid.New(), uuid.New()
	store := &iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}}
	deps := coverageDeps(newTestIAM(store))
	lookup := chatLookup{conversations: map[uuid.UUID]*agentdom.AgentConversation{
		conversation: {ID: conversation, AgentID: agent},
	}}
	deps.Conversations, deps.ChatSessions = lookup, lookup
	deps.APIKeyAuth = stubKeyAuth{&apikeydom.APIKey{ID: uuid.New(), AccountID: uuid.New(), AccountKind: accountdom.KindUser}}

	answered := 0
	for _, rt := range walkGates(t, deps) {
		if !strings.Contains(rt.pattern, "/permission-requests/") {
			continue
		}
		answered++
		path := strings.NewReplacer("{projectId}", project.String(), "{conversationId}", conversation.String(),
			"{requestId}", "r-1").Replace(rt.pattern)
		serve := func(header, value string) *httptest.ResponseRecorder {
			req := httptest.NewRequestWithContext(t.Context(), rt.method, path, nil)
			req.Header.Set(header, value)
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			return rec
		}
		if rec := serve("Authorization", "Bearer "+issueAccessTokenForRouterTests(t)); rec.Code != http.StatusNoContent {
			t.Errorf("%s with a session: got %d %s, want 204", rt.key(), rec.Code, rec.Body)
		}
		if rec := serve("X-API-Key", "paca_key"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "session authentication") {
			t.Errorf("%s with an API key: got %d %s, want 403 for not being a session", rt.key(), rec.Code, rec.Body)
		}
	}
	if answered != 2 {
		t.Errorf("found %d answer routes, want the project's and the global chat's", answered)
	}
}
