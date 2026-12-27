package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ory/fosite"

	"github.com/Paca-AI/api/internal/apierr"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// maxConsentBody caps a consent decision: the authorize query it carries is
// a few hundred bytes.
const maxConsentBody = 16 << 10

// OAuthClientReader looks up a registered client for display.
type OAuthClientReader interface {
	Get(ctx context.Context, id string) (*oauthdom.Client, error)
}

// ConsentAgentReader finds the agent of an agent sign-in, by the scope of the
// route the consent came in on.
type ConsentAgentReader interface {
	GetAgent(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error)
	GetGlobalAgent(ctx context.Context, agentID uuid.UUID) (*agentdom.Agent, error)
}

// OAuthConsentHandler is the API behind the web consent page
// (/oauth/consent): it tells the page what is being asked and, on the user's
// decision, issues the authorization code (or the access_denied error) as a
// URL for the page to send the browser to. It is session-only and for human
// users only. Unlike the /oauth/* protocol endpoints it answers in Paca's
// usual envelope, since its only client is Paca's own web app.
//
// Signing in to an agent (the "agent" scope) is approved on the agent's own
// consent routes, which the router gates like minting that agent's API key.
type OAuthConsentHandler struct {
	agents    ConsentAgentReader
	provider  fosite.OAuth2Provider
	clients   OAuthClientReader
	publicURL string
}

// NewOAuthConsentHandler returns a handler over the fosite provider.
func NewOAuthConsentHandler(provider fosite.OAuth2Provider, clients OAuthClientReader, publicURL string) *OAuthConsentHandler {
	return &OAuthConsentHandler{provider: provider, clients: clients, publicURL: strings.TrimRight(publicURL, "/")}
}

// WithAgents enables the agent consent routes and returns the handler.
func (h *OAuthConsentHandler) WithAgents(agents ConsentAgentReader) *OAuthConsentHandler {
	h.agents = agents
	return h
}

// consentCaller returns the signed-in human. Only a web session of a user
// may consent: an agent, a service account, an API key or an OAuth token
// must not be able to grant an MCP client access to a user's account. The
// router already refuses non-sessions; this is the second lock.
func consentCaller(w http.ResponseWriter, r *http.Request) (httpmw.Principal, bool) {
	p, ok := httpmw.PrincipalFrom(r)
	if !ok || p.Kind != accountdom.KindUser || p.Method != httpmw.MethodSession {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "only a signed-in user can authorize a connector"))
		return httpmw.Principal{}, false
	}
	return p, true
}

// validate re-runs what /oauth/authorize ran on the forwarded query, so the
// page can never show, and the API never issue, a request /authorize would
// have refused (the query travels through the browser and can be edited).
func (h *OAuthConsentHandler) validate(w http.ResponseWriter, r *http.Request, rawQuery string) (fosite.AuthorizeRequester, bool) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "/oauth/authorize?"+rawQuery, nil)
	var ar fosite.AuthorizeRequester
	if err == nil {
		ar, err = h.provider.NewAuthorizeRequest(r.Context(), req)
	}
	if err == nil {
		err = oauthsvc.CheckAuthorizeRequest(ar, h.publicURL)
	}
	if err != nil {
		slog.Info("oauth consent rejected", "error", fosite.ErrorToRFC6749Error(err).ErrorField)
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid authorization request"))
		return nil, false
	}
	return ar, true
}

// consentTarget resolves what a consent route may grant: the caller's own
// account (a nil agent) or one agent. It answers the request and returns false
// when this route cannot decide it.
type consentTarget func(w http.ResponseWriter, r *http.Request, ar fosite.AuthorizeRequester, approve bool) (*agentdom.Agent, bool)

// ownAccount is the target of /oauth/consent. An agent sign-in can be denied
// there, never approved: nothing there checked the caller's rights on it.
func (h *OAuthConsentHandler) ownAccount(w http.ResponseWriter, r *http.Request, ar fosite.AuthorizeRequester, approve bool) (*agentdom.Agent, bool) {
	if approve && ar.GetRequestedScopes().Has(oauthsvc.ScopeAgent) {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "an agent sign-in is approved on the agent's consent page"))
		return nil, false
	}
	return nil, true
}

// routeAgent is the target of the agent consent routes. The request must ask
// for exactly the agent (and project) in the path, which is what the router
// authorized.
func (h *OAuthConsentHandler) routeAgent(w http.ResponseWriter, r *http.Request, ar fosite.AuthorizeRequester, _ bool) (*agentdom.Agent, bool) {
	mismatch := func() (*agentdom.Agent, bool) {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid authorization request"))
		return nil, false
	}
	grant, ok := oauthsvc.AgentRequest(ar)
	agentID, err := uuid.Parse(chi.URLParam(r, "agentId"))
	if !ok || err != nil || grant.AgentID != agentID || h.agents == nil {
		return mismatch()
	}
	var agent *agentdom.Agent
	if raw := chi.URLParam(r, "projectId"); raw == "" {
		if grant.ProjectID != nil {
			return mismatch()
		}
		agent, err = h.agents.GetGlobalAgent(r.Context(), agentID)
	} else {
		projectID, perr := uuid.Parse(raw)
		if perr != nil || grant.ProjectID == nil || *grant.ProjectID != projectID {
			return mismatch()
		}
		agent, err = h.agents.GetAgent(r.Context(), projectID, agentID)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return nil, false
	}
	// Only an agent that runs on someone's own computer has a use for this.
	if agent.AgentType != agentdom.AgentTypeACP {
		presenter.Error(w, r, agentdom.ErrAgentTypeInvalid)
		return nil, false
	}
	return agent, true
}

// Show handles GET /api/v1/oauth/consent?<authorize query>.
func (h *OAuthConsentHandler) Show(w http.ResponseWriter, r *http.Request) {
	h.show(w, r, h.ownAccount)
}

// ShowAgent handles GET .../agents/{agentId}/oauth-consent?<authorize query>.
func (h *OAuthConsentHandler) ShowAgent(w http.ResponseWriter, r *http.Request) {
	h.show(w, r, h.routeAgent)
}

func (h *OAuthConsentHandler) show(w http.ResponseWriter, r *http.Request, target consentTarget) {
	if _, ok := consentCaller(w, r); !ok {
		return
	}
	ar, ok := h.validate(w, r, r.URL.RawQuery)
	if !ok {
		return
	}
	agent, ok := target(w, r, ar, true)
	if !ok {
		return
	}
	client, err := h.clients.Get(r.Context(), ar.GetClient().GetID())
	if err != nil {
		if !errors.Is(err, oauthdom.ErrClientNotFound) {
			slog.Error("oauth consent: load client", "error", err)
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid authorization request"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	redirect := ar.GetRedirectURI()
	// Dynamic registration makes client_name optional; show where the user
	// is sent back to rather than an empty name.
	name := strings.TrimSpace(client.Name)
	if name == "" {
		name = redirect.Host
	}
	view := map[string]any{
		"clientId":     client.ID,
		"clientName":   name,
		"redirectHost": redirect.Host,
		"loopbackOnly": oauthdom.IsLoopbackHost(redirect.Hostname()),
		"scopes":       []string(ar.GetRequestedScopes()),
	}
	if agent != nil {
		view["agent"] = map[string]any{"id": agent.ID, "name": agent.Name, "handle": agent.Handle}
	}
	presenter.OK(w, r, view)
}

type consentDecision struct {
	Query   *string `json:"query"`
	Approve *bool   `json:"approve"`
}

// Decide handles POST /api/v1/oauth/consent with {query, approve}. CSRF: the
// session cookie is SameSite=Lax and the body must be JSON, which a
// cross-site form cannot send and a cross-site fetch cannot send without a
// CORS preflight, so anything else is refused with 415.
func (h *OAuthConsentHandler) Decide(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.ownAccount)
}

// DecideAgent is Decide on an agent's consent route.
func (h *OAuthConsentHandler) DecideAgent(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.routeAgent)
}

func (h *OAuthConsentHandler) decide(w http.ResponseWriter, r *http.Request, target consentTarget) {
	p, ok := consentCaller(w, r)
	if !ok {
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		presenter.Error(w, r, apierr.New(apierr.CodeUnsupportedMediaType, "send the decision as application/json"))
		return
	}
	var d consentDecision
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConsentBody)).Decode(&d); err != nil || d.Query == nil || d.Approve == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "body must be {\"query\": string, \"approve\": boolean}"))
		return
	}
	ar, ok := h.validate(w, r, strings.TrimPrefix(*d.Query, "?"))
	if !ok {
		return
	}

	agent, ok := target(w, r, ar, *d.Approve)
	if !ok {
		return
	}

	// fosite writes the redirect it wants; capture it as the URL for the page.
	cw := &captureWriter{header: http.Header{}}
	ctx := r.Context()
	if *d.Approve {
		for _, s := range ar.GetRequestedScopes() {
			ar.GrantScope(s)
		}
		ar.GrantAudience(oauthsvc.Resource(h.publicURL))
		session := &fosite.DefaultSession{Subject: p.AccountID.String()}
		if agent != nil {
			// The grant acts as the agent; who approved it is kept with it.
			session.Subject = agent.ID.String()
			session.Extra = map[string]any{oauthsvc.GrantedByExtra: p.AccountID.String()}
		}
		resp, err := h.provider.NewAuthorizeResponse(ctx, ar, session)
		if err != nil {
			h.provider.WriteAuthorizeError(ctx, cw, ar, err)
		} else {
			h.provider.WriteAuthorizeResponse(ctx, cw, ar, resp)
		}
	} else {
		h.provider.WriteAuthorizeError(ctx, cw, ar, fosite.ErrAccessDenied.WithHint("The user denied the request."))
	}
	to := cw.header.Get("Location")
	if to == "" {
		slog.Error("oauth consent: fosite wrote no redirect", "client_id", ar.GetClient().GetID())
		presenter.Error(w, r, errors.New("oauth consent failed"))
		return
	}
	// Never log the redirect: on approval it carries the authorization code.
	attrs := []any{"client_id", ar.GetClient().GetID(), "account_id", p.AccountID, "approved", *d.Approve}
	if agent != nil {
		attrs = append(attrs, "agent_id", agent.ID)
	}
	slog.Info("oauth consent decided", attrs...)
	w.Header().Set("Cache-Control", "no-store")
	presenter.OK(w, r, map[string]string{"redirectTo": to})
}

// captureWriter records the headers fosite sets so the redirect it would
// have sent can be returned as data instead.
type captureWriter struct{ header http.Header }

func (c *captureWriter) Header() http.Header         { return c.header }
func (c *captureWriter) Write(b []byte) (int, error) { return len(b), nil }
func (c *captureWriter) WriteHeader(int)             {}
