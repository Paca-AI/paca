package handler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

// maxRegisterBody caps a Dynamic Client Registration request body.
const maxRegisterBody = 16 << 10

// OAuthRegisterHandler serves OAuth 2.0 Dynamic Client Registration
// (RFC 7591) for remote MCP clients. It is public: an MCP client registers
// itself before any user is involved, so what it may register is bounded by
// the redirect URI allow-list, not by who calls.
type OAuthRegisterHandler struct {
	repo oauthdom.ClientRepository
	// allowlist returns the operator's exact non-loopback redirect URIs. It
	// is called per request so an admin change applies without a restart.
	allowlist RedirectURIAllowlist
}

// RedirectURIAllowlist returns the redirect URIs accepted at registration.
type RedirectURIAllowlist func(ctx context.Context) []string

// NewOAuthRegisterHandler returns a handler storing clients in repo.
// allowlist returns the operator's exact non-loopback redirect URIs.
func NewOAuthRegisterHandler(repo oauthdom.ClientRepository, allowlist RedirectURIAllowlist) *OAuthRegisterHandler {
	return &OAuthRegisterHandler{repo: repo, allowlist: allowlist}
}

// Register handles POST /oauth/register. Errors use the RFC 7591 shape
// ({"error","error_description"}), not Paca's envelope, because OAuth
// clients parse the standard one.
func (h *OAuthRegisterHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req oauthdom.RegistrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRegisterBody)).Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, oauthdom.ErrInvalidClientMetadata, "request body must be a JSON object of at most 16 KiB")
		return
	}
	c, err := oauthdom.ValidateRegistration(req, h.allowlist(r.Context()))
	if err != nil {
		var re *oauthdom.RegistrationError
		if errors.As(err, &re) {
			writeOAuthError(w, http.StatusBadRequest, re.Code, re.Description)
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}

	c.ID = uuid.NewString()
	c.CreatedAt = time.Now().UTC()
	var secret string
	if !c.IsPublic() {
		b := make([]byte, 32)
		_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
		secret = base64.RawURLEncoding.EncodeToString(b)
		if c.SecretHash, err = bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost); err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
			return
		}
	}
	if err := h.repo.Create(r.Context(), c); err != nil {
		slog.Error("oauth client registration failed", "error", err)
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	slog.Info("oauth client registered", "client_id", c.ID, "auth_method", c.TokenEndpointAuthMethod)

	resp := map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.CreatedAt.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                c.GrantTypes,
		"response_types":             c.ResponseTypes,
		"token_endpoint_auth_method": c.TokenEndpointAuthMethod,
		"scope":                      strings.Join(c.Scopes, " "),
	}
	if secret != "" {
		// Shown once; only the bcrypt hash is stored. 0 = never expires.
		resp["client_secret"] = secret
		resp["client_secret_expires_at"] = 0
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

// writeOAuthError writes an RFC 6749 §5.2 / RFC 7591 §3.2.2 error body.
func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	body := map[string]string{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
