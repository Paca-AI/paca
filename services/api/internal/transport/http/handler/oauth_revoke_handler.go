package handler

import (
	"log/slog"
	"net/http"

	"github.com/ory/fosite"
)

// OAuthRevokeHandler serves POST /oauth/revoke (RFC 7009) with fosite's
// revocation handler. Revoking the access token or the refresh token deletes
// the whole grant (fosite revokes by request ID), a token that is unknown or
// already gone still answers 200 (RFC 7009 2.2), and so does a token issued
// to another client, which is left alone (fosite reveals nothing about it).
type OAuthRevokeHandler struct {
	provider fosite.OAuth2Provider
}

// NewOAuthRevokeHandler returns a handler over the fosite provider.
func NewOAuthRevokeHandler(provider fosite.OAuth2Provider) *OAuthRevokeHandler {
	return &OAuthRevokeHandler{provider: provider}
}

// Revoke handles POST /oauth/revoke. Like /oauth/token it answers in the
// RFC 6749 JSON shape, with Cache-Control: no-store, and logs the error name
// only: the request holds the token and the client secret.
func (h *OAuthRevokeHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenBody)

	err := h.provider.NewRevocationRequest(r.Context(), r)
	if err != nil {
		name := fosite.ErrorToRFC6749Error(err).ErrorField
		if name == "server_error" || name == "temporarily_unavailable" {
			slog.Error("oauth revoke failed", "error", name)
		} else {
			slog.Info("oauth revoke rejected", "error", name)
		}
	}
	h.provider.WriteRevocationResponse(r.Context(), w, err)
}
