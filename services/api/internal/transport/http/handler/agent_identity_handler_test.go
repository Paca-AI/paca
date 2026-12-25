package handler_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

type fakeAgentByID map[uuid.UUID]*agentdom.Agent

func (f fakeAgentByID) FindAgentByID(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f[id]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

type recordingGrantRevoker struct {
	agents []uuid.UUID
	err    error
}

func (r *recordingGrantRevoker) RevokeAgentGrants(_ context.Context, id uuid.UUID) error {
	r.agents = append(r.agents, id)
	return r.err
}

func asAgent(method, path string, agentID uuid.UUID) *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	return req.WithContext(httpmw.WithAgentID(req.Context(), agentID))
}

func TestAgentGetMe(t *testing.T) {
	agentID, projectID := uuid.New(), uuid.New()
	h := handler.NewAgentHandler(nil, "", "", "").WithIdentityReader(fakeAgentByID{
		agentID: {ID: agentID, ProjectID: projectID, Name: "Builder", Handle: "builder", AgentType: agentdom.AgentTypeACP},
	})

	rec := httptest.NewRecorder()
	h.GetMe(rec, asAgent(http.MethodGet, "/agents/me", agentID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	got := data(t, rec)
	if got["id"] != agentID.String() || got["name"] != "Builder" || got["project_id"] != projectID.String() {
		t.Errorf("data = %v", got)
	}

	rec = httptest.NewRecorder()
	h.GetMe(rec, withPrincipal(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/agents/me", nil), session(uuid.New())))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("a user: status = %d, want 401", rec.Code)
	}
}

// The ticket has the format agent-runner verifies: base64url of
// "bridge|<agent>|<expiry>|<grant>|<hmac>".
func TestAgentBridgeTicket(t *testing.T) {
	const key = "internal-key"
	agentID := uuid.New()
	h := handler.NewAgentHandler(nil, "", key, "")

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/agents/me/bridge-ticket", nil)
	h.BridgeTicket(rec, withPrincipal(req, httpmw.Principal{AccountID: agentID, Kind: accountdom.KindAgent, Method: httpmw.MethodOAuth, GrantID: "grant-1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var env struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(env.Data.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 5 || parts[0] != "bridge" || parts[1] != agentID.String() || parts[3] != "grant-1" {
		t.Fatalf("ticket = %q", raw)
	}
	expires, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || expires <= time.Now().Unix() || expires > time.Now().Add(2*time.Minute).Unix() {
		t.Errorf("expires = %q", parts[2])
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(strings.Join(parts[:4], "|")))
	if parts[4] != hex.EncodeToString(mac.Sum(nil)) {
		t.Error("bad signature")
	}
}

// Replacing the bridge token also signs out every computer running the agent.
func TestNewBridgeTokenEndsAgentSignIns(t *testing.T) {
	agentID := uuid.New()
	serve := func(revoker *recordingGrantRevoker) *httptest.ResponseRecorder {
		h := handler.NewAgentHandler(&mockAgentSvc{}, "", "", "").WithAgentGrantRevoker(revoker)
		r := chi.NewRouter()
		r.Post("/projects/{projectId}/agents/{agentId}/acp-bridge-token", h.GenerateACPBridgeToken)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost,
			"/projects/"+uuid.NewString()+"/agents/"+agentID.String()+"/acp-bridge-token", nil))
		return rec
	}

	revoker := &recordingGrantRevoker{}
	if rec := serve(revoker); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(revoker.agents) != 1 || revoker.agents[0] != agentID {
		t.Errorf("revoked %v, want %s", revoker.agents, agentID)
	}
	// A failed revoke must not look like success.
	if rec := serve(&recordingGrantRevoker{err: errors.New("db down")}); rec.Code < 500 {
		t.Errorf("status = %d, want a server error", rec.Code)
	}
}
