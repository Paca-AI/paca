package handler

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/ory/fosite"

	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// maxTokenBody caps a token request: a code, a PKCE verifier (at most 128
// characters) and a client id are a few hundred bytes.
const maxTokenBody = 16 << 10

// OAuthTokenHandler serves POST /oauth/token (RFC 6749 3.2): the
// authorization_code grant (PKCE verifier required) and refresh_token grant
// (rotating), for the clients registered through DCR. Every protocol
// decision (client authentication, PKCE, code and refresh validity, replay
// detection and revocation) is fosite's; this handler adds the RFC 8707
// resource check and the response hygiene.
type OAuthTokenHandler struct {
	provider  fosite.OAuth2Provider
	publicURL string
}

// NewOAuthTokenHandler returns a handler over the fosite provider.
// publicURL is the externally reachable origin (the OAuth issuer).
func NewOAuthTokenHandler(provider fosite.OAuth2Provider, publicURL string) *OAuthTokenHandler {
	return &OAuthTokenHandler{provider: provider, publicURL: strings.TrimRight(publicURL, "/")}
}

// Token handles POST /oauth/token. Responses, errors included, carry
// Cache-Control: no-store (RFC 6749 5.1) and use the RFC 6749 JSON shape.
func (h *OAuthTokenHandler) Token(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenBody)

	ar, err := h.provider.NewAccessRequest(ctx, r, &fosite.DefaultSession{})
	if err == nil {
		// NewAccessRequest has parsed the body; r.PostForm is what it used.
		err = oauthsvc.CheckTokenResource(r.PostForm, h.publicURL)
	}
	if err != nil {
		h.fail(w, r, ar, err)
		return
	}
	resp, err := h.provider.NewAccessResponse(ctx, ar)
	if err != nil {
		h.fail(w, r, ar, err)
		return
	}
	h.provider.WriteAccessResponse(ctx, w, ar, resp)
}

// fail writes the OAuth error. It logs the error name only: never the
// request (it holds the code, verifier, refresh token and client secret) nor
// fosite's hint text.
func (h *OAuthTokenHandler) fail(w http.ResponseWriter, r *http.Request, ar fosite.AccessRequester, err error) {
	name := fosite.ErrorToRFC6749Error(err).ErrorField
	if name == "server_error" {
		slog.Error("oauth token failed", "error", name)
	} else {
		slog.Info("oauth token rejected", "error", name)
	}
	h.provider.WriteAccessError(r.Context(), w, ar, err)
}
