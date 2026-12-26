package handler

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// OAuthConnectorHandler lets a signed-in user see and end the clients they
// authorized, for their own account or for an agent: GET and DELETE
// /api/v1/users/me/oauth-connectors. Both are for a human's own web session
// only, so a connector (or a leaked API key) can neither list its siblings
// nor re-create itself after being revoked. They answer in Paca's usual
// envelope.
type OAuthConnectorHandler struct {
	store           oauthdom.ConnectorStore
	disconnectAgent func(uuid.UUID)
}

// WithAgentDisconnect sets what ends an agent's live bridge when its grant is
// revoked, and returns the handler.
func (h *OAuthConnectorHandler) WithAgentDisconnect(disconnect func(uuid.UUID)) *OAuthConnectorHandler {
	h.disconnectAgent = disconnect
	return h
}

// NewOAuthConnectorHandler returns a handler over store.
func NewOAuthConnectorHandler(store oauthdom.ConnectorStore) *OAuthConnectorHandler {
	return &OAuthConnectorHandler{store: store}
}

// connectorCaller returns the signed-in human. The router already applies
// RequireJWTAuth; this is the second lock, as for consent.
func connectorCaller(w http.ResponseWriter, r *http.Request) (httpmw.Principal, bool) {
	p, ok := httpmw.PrincipalFrom(r)
	if !ok || p.Kind != accountdom.KindUser || p.Method != httpmw.MethodSession {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "only a signed-in user can manage connectors"))
		return httpmw.Principal{}, false
	}
	return p, true
}

type connectorView struct {
	ClientID   string `json:"clientId"`
	ClientName string `json:"clientName"`
	// AgentID and AgentName are set when the grant acts as an agent.
	AgentID      *uuid.UUID `json:"agentId,omitempty"`
	AgentName    string     `json:"agentName,omitempty"`
	RedirectHost string     `json:"redirectHost"`
	Scopes       []string   `json:"scopes"`
	CreatedAt    string     `json:"createdAt"`
	LastUsedAt   *string    `json:"lastUsedAt"`
}

// List handles GET /api/v1/users/me/oauth-connectors.
func (h *OAuthConnectorHandler) List(w http.ResponseWriter, r *http.Request) {
	p, ok := connectorCaller(w, r)
	if !ok {
		return
	}
	cs, err := h.store.ListConnectors(r.Context(), p.AccountID)
	if err != nil {
		slog.Error("oauth connectors: list", "error", err)
		presenter.Error(w, r, err)
		return
	}
	out := make([]connectorView, 0, len(cs))
	for _, c := range cs {
		v := connectorView{
			ClientID: c.ClientID, ClientName: c.ClientName, Scopes: append([]string{}, c.Scopes...),
			AgentID: c.AgentID, AgentName: c.AgentName,
			CreatedAt: c.CreatedAt.UTC().Format(time.RFC3339),
		}
		if len(c.RedirectURIs) > 0 {
			if u, err := url.Parse(c.RedirectURIs[0]); err == nil {
				v.RedirectHost = u.Host
			}
		}
		if c.LastUsedAt != nil {
			s := c.LastUsedAt.UTC().Format(time.RFC3339)
			v.LastUsedAt = &s
		}
		out = append(out, v)
	}
	w.Header().Set("Cache-Control", "no-store")
	presenter.OK(w, r, out)
}

// Revoke handles DELETE /api/v1/users/me/oauth-connectors/{clientId}: it
// deletes every token of the caller's grants to that client, so its access
// tokens get 401 at once and its refresh tokens stop working. It answers 204
// whether or not a grant existed.
func (h *OAuthConnectorHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := connectorCaller(w, r)
	if !ok {
		return
	}
	clientID := chi.URLParam(r, "clientId")
	agents, err := h.store.RevokeConnector(r.Context(), p.AccountID, clientID)
	if err != nil {
		slog.Error("oauth connectors: revoke", "error", err)
		presenter.Error(w, r, err)
		return
	}
	// A bridge stays connected after its token is gone, so end it now.
	if h.disconnectAgent != nil {
		for _, id := range agents {
			h.disconnectAgent(id)
		}
	}
	slog.Info("oauth connector revoked", "client_id", clientID, "account_id", p.AccountID)
	presenter.NoContent(w)
}
