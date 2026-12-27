package handler

import (
	"encoding/json"
	"net/http"
	"strings"
)

// OAuthMetadataHandler serves the OAuth discovery documents remote MCP
// clients read before they hold any credential: the protected-resource
// metadata (RFC 9728) for the MCP endpoint and the authorization-server
// metadata (RFC 8414) for the API's OAuth 2.1 server. Both are derived from
// the deployment's public URL, which is the issuer.
type OAuthMetadataHandler struct {
	protectedResource   []byte
	authorizationServer []byte
}

// NewOAuthMetadataHandler builds both documents from publicURL, the origin
// clients reach Paca at (config validates it when OAuth is enabled).
func NewOAuthMetadataHandler(publicURL string) *OAuthMetadataHandler {
	issuer := strings.TrimRight(publicURL, "/")
	// The protocol endpoints live under /oauth/ (one gateway prefix); only
	// what the server implements is advertised: Authorization Code + PKCE S256,
	// refresh rotation, revocation and Dynamic Client Registration.
	authMethods := []string{"none", "client_secret_basic", "client_secret_post"}
	// The "agent" scope is deliberately not advertised: MCP clients may ask
	// for every listed scope, and it is only for `paca agent login`.
	scopes := []string{"mcp", "offline_access"}

	pr, _ := json.Marshal(map[string]any{
		"resource":                 issuer + "/mcp",
		"authorization_servers":    []string{issuer},
		"scopes_supported":         scopes,
		"bearer_methods_supported": []string{"header"},
	})
	as, _ := json.Marshal(map[string]any{
		"issuer":                                     issuer,
		"authorization_endpoint":                     issuer + "/oauth/authorize",
		"token_endpoint":                             issuer + "/oauth/token",
		"registration_endpoint":                      issuer + "/oauth/register",
		"revocation_endpoint":                        issuer + "/oauth/revoke",
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"scopes_supported":                           scopes,
		"token_endpoint_auth_methods_supported":      authMethods,
		"revocation_endpoint_auth_methods_supported": authMethods,
	})
	return &OAuthMetadataHandler{protectedResource: pr, authorizationServer: as}
}

// ProtectedResource serves GET /.well-known/oauth-protected-resource[/mcp].
func (h *OAuthMetadataHandler) ProtectedResource(w http.ResponseWriter, _ *http.Request) {
	writeMetadata(w, h.protectedResource)
}

// AuthorizationServer serves GET /.well-known/oauth-authorization-server.
func (h *OAuthMetadataHandler) AuthorizationServer(w http.ResponseWriter, _ *http.Request) {
	writeMetadata(w, h.authorizationServer)
}

func writeMetadata(w http.ResponseWriter, doc []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(doc)
}
