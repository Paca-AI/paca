package handler

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/ory/fosite"

	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// OAuthAuthorizeHandler serves GET /oauth/authorize. It is public and
// stateless: it validates the request and sends the browser to the web
// consent page with the query unchanged. Login and consent happen there; the
// authorization code is only issued by the session-only consent API.
type OAuthAuthorizeHandler struct {
	provider   fosite.OAuth2Provider
	publicURL  string
	consentURL string
}

// NewOAuthAuthorizeHandler returns a handler for the given provider.
// publicURL is the externally reachable origin (the OAuth issuer).
func NewOAuthAuthorizeHandler(provider fosite.OAuth2Provider, publicURL string) *OAuthAuthorizeHandler {
	base := strings.TrimRight(publicURL, "/")
	return &OAuthAuthorizeHandler{provider: provider, publicURL: base, consentURL: base + "/oauth/consent"}
}

// Authorize handles GET /oauth/authorize. An unknown client or an
// unregistered redirect URI gets a 400 here and is never redirected to
// (RFC 6749 4.1.2.1); any other problem is returned to the registered
// redirect URI as an OAuth error. All of it happens before the user is shown
// a consent page.
func (h *OAuthAuthorizeHandler) Authorize(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ar, err := h.provider.NewAuthorizeRequest(ctx, r)
	if err == nil {
		err = oauthsvc.CheckAuthorizeRequest(ar, h.publicURL)
	}
	if err != nil {
		// Log the error name only: never the query, which holds the PKCE
		// challenge and state, nor fosite's hint text.
		slog.Info("oauth authorize rejected", "client_id", ar.GetClient().GetID(), "error", fosite.ErrorToRFC6749Error(err).ErrorField)
		h.provider.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// The target is PUBLIC_URL plus a fixed path: the client controls only
	// the query, so this can never be an open redirect.
	http.Redirect(w, r, h.consentURL+"?"+r.URL.RawQuery, http.StatusFound)
}
