package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// chatLookup resolves the fixture's conversations and chat sessions; every
// other id is missing.
type chatLookup struct {
	conversations map[uuid.UUID]*agentdom.AgentConversation
	sessions      map[uuid.UUID]*agentdom.AgentChatSession
}

func (l chatLookup) FindConversationByID(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
	if c, ok := l.conversations[id]; ok {
		return c, nil
	}
	return nil, agentdom.ErrConversationNotFound
}

func (l chatLookup) FindChatSessionByID(_ context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error) {
	if s, ok := l.sessions[id]; ok {
		return s, nil
	}
	return nil, agentdom.ErrChatSessionNotFound
}

// Every global chat route needs conversations:read or conversations:write on
// the agent the chat is with, wherever the request names it.
func TestGlobalChatRoutesNeedConversationsOnTheAgent(t *testing.T) {
	agent, other, project := uuid.New(), uuid.New(), uuid.New()
	conv, sess := uuid.New(), uuid.New()
	lookup := chatLookup{
		conversations: map[uuid.UUID]*agentdom.AgentConversation{conv: {ID: conv, AgentID: agent}},
		sessions:      map[uuid.UUID]*agentdom.AgentChatSession{sess: {ID: sess, AgentID: agent}},
	}
	read, write := "conversations:read", "conversations:write"
	c := "/api/v1/agents/conversations/" + conv.String()
	routes := []struct {
		method, path, action string
		collection           bool
	}{
		{"POST", "/api/v1/agents/resolve-auto", write, true},
		{"GET", "/api/v1/agents/conversations", read, true},
		{"GET", "/api/v1/agents/" + agent.String() + "/chat-sessions", read, false},
		{"POST", "/api/v1/agents/" + agent.String() + "/chat-sessions", write, false},
		{"POST", "/api/v1/agents/chat-sessions/" + sess.String() + "/messages", write, false},
		{"GET", c, read, false},
		{"GET", c + "/events", read, false},
		{"POST", c + "/heartbeat", read, false},
		{"POST", c + "/stop", write, false},
		{"POST", c + "/pause", write, false},
		{"POST", c + "/permission-requests/r-1/answer", write, false},
		{"POST", c + "/messages", write, false},
		{"PATCH", c, write, false},
		{"DELETE", c, write, false},
	}
	both := []string{read, write}
	srv := newGlobalChatServer(t, lookup)
	onAgent := "agent/" + agent.String()

	for _, rt := range routes {
		opposite := read
		if rt.action == read {
			opposite = write
		}
		// A grant or a Deny on one agent only: the collection routes ask about
		// every agent and leave the narrowing to the list query.
		one, oneDenied := http.StatusNoContent, http.StatusForbidden
		if rt.collection {
			one, oneDenied = http.StatusForbidden, http.StatusNoContent
		}
		for _, tc := range []struct {
			name   string
			grants []iam.Grant
			want   int
		}{
			{"the action on every agent", []iam.Grant{platformRole(allow([]string{rt.action}, "agent", "agent/*"))}, http.StatusNoContent},
			{"star holder", []iam.Grant{platformRole(allow([]string{"*"}, "*"))}, http.StatusNoContent},
			{"no role", nil, http.StatusForbidden},
			{"only the other action", []iam.Grant{platformRole(allow([]string{opposite}, "agent", "agent/*"))}, http.StatusForbidden},
			{"agents:read is not enough", []iam.Grant{platformRole(allow([]string{"agents:read", "users:read"}, testPlatformRoots...))}, http.StatusForbidden},
			{"a project role does not reach it", []iam.Grant{projectRole(project.String(), allow(both, "project/*", "agent/*"))}, http.StatusForbidden},
			{"denied", []iam.Grant{platformRole(allow([]string{"*"}, "*"), deny([]string{rt.action}, "agent/*"))}, http.StatusForbidden},
			{"this agent only", []iam.Grant{platformRole(allow(both, onAgent))}, one},
			{"another agent only", []iam.Grant{platformRole(allow(both, "agent/"+other.String()))}, http.StatusForbidden},
			{"every agent but this one", []iam.Grant{platformRole(allow(both, "agent/*"), deny(both, onAgent))}, oneDenied},
		} {
			t.Run(rt.method+" "+strings.TrimPrefix(rt.path, "/api/v1/agents/")+"/"+tc.name, func(t *testing.T) {
				if got := srv.serve(t, tc.grants, rt.method, rt.path); got != tc.want {
					t.Errorf("got %d, want %d", got, tc.want)
				}
			})
		}
	}
}

// An id that names no conversation or global session, a project's session
// included, passes the gate for whoever may chat with every global agent (the
// service then answers 404) and is refused for everyone else.
func TestGlobalChatGatesOnMissingIDs(t *testing.T) {
	project, projectSession, agent := uuid.New(), uuid.New(), uuid.New()
	srv := newGlobalChatServer(t, chatLookup{sessions: map[uuid.UUID]*agentdom.AgentChatSession{
		projectSession: {ID: projectSession, AgentID: agent, ProjectID: project},
	}})
	both := []string{"conversations:read", "conversations:write"}
	base := "/api/v1/agents"
	c := base + "/conversations/" + uuid.NewString()
	me := base + "/me/conversations/" + uuid.NewString()
	for _, rt := range []struct{ method, path string }{
		{"POST", base + "/chat-sessions/" + uuid.NewString() + "/messages"},
		{"POST", base + "/chat-sessions/" + projectSession.String() + "/messages"},
		{"GET", c}, {"GET", c + "/events"}, {"POST", c + "/heartbeat"},
		{"POST", c + "/stop"}, {"POST", c + "/pause"}, {"POST", c + "/messages"}, {"POST", c + "/permission-requests/r-1/answer"},
		{"PATCH", c}, {"DELETE", c},
		{"GET", me}, {"GET", me + "/events"},
	} {
		for _, tc := range []struct {
			name   string
			grants []iam.Grant
			want   int
		}{
			{"every agent", []iam.Grant{platformRole(allow(both, "agent", "agent/*"))}, http.StatusNoContent},
			{"every agent but one", []iam.Grant{platformRole(allow(both, "agent/*"), deny(both, "agent/"+agent.String()))}, http.StatusNoContent},
			{"no role", nil, http.StatusForbidden},
			{"one agent only", []iam.Grant{platformRole(allow(both, "agent/"+agent.String()))}, http.StatusForbidden},
			{"the project only", []iam.Grant{projectRole(project.String(), allow(both, "project/*"))}, http.StatusForbidden},
		} {
			if got := srv.serve(t, tc.grants, rt.method, rt.path); got != tc.want {
				t.Errorf("%s %s, %s: got %d, want %d", rt.method, rt.path, tc.name, got, tc.want)
			}
		}
	}
}

// Picking an agent stays open: the project "add member" dialog uses it.
func TestListingGlobalAgentsNeedsNoPermission(t *testing.T) {
	if got := newGlobalChatServer(t, chatLookup{}).serve(t, nil, "GET", "/api/v1/agents/"); got != http.StatusNoContent {
		t.Errorf("got %d, want 204", got)
	}
}

// globalChatServer serves the /agents routes' real middleware chains over stub
// endpoints, for a signed-in user holding whatever grants a request is given.
type globalChatServer struct {
	store  *iamUserStore
	routes []routeGates
}

func newGlobalChatServer(t *testing.T, lookup chatLookup) *globalChatServer {
	t.Helper()
	s := &globalChatServer{store: &iamUserStore{}}
	deps := coverageDeps(newTestIAM(s.store))
	deps.Conversations, deps.ChatSessions = lookup, lookup
	for _, rt := range walkGates(t, deps) {
		if strings.HasPrefix(rt.pattern, "/api/v1/agents/") {
			s.routes = append(s.routes, rt)
		}
	}
	return s
}

func (s *globalChatServer) serve(t *testing.T, grants []iam.Grant, method, path string) int {
	t.Helper()
	s.store.grants = grants
	token := issueAccessTokenForRouterTests(t)
	for _, rt := range s.routes {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed { // not this route
			return rec.Code
		}
	}
	t.Fatalf("no route for %s %s", method, path)
	return 0
}
