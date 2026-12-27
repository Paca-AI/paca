// Package oauthdom holds the OAuth 2.1 authorization server domain (remote
// MCP, #906): the clients that register through Dynamic Client Registration
// (RFC 7591) and the rules their metadata must meet.
package oauthdom

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits on a registration request.
const (
	MaxRedirectURIs    = 10
	MaxRedirectURILen  = 2000
	MaxClientNameRunes = 100
)

// RFC 7591 §3.2.2 error codes.
const (
	ErrInvalidRedirectURI    = "invalid_redirect_uri"
	ErrInvalidClientMetadata = "invalid_client_metadata"
)

// Scopes a client may register and request.
const (
	// ScopeMCP acts as the user, as the MCP server does.
	ScopeMCP = "mcp"
	// ScopeOfflineAccess also gets a refresh token.
	ScopeOfflineAccess = "offline_access"
	// ScopeAgent acts as one agent instead of the user. The paca CLI asks for
	// it to run that agent on the user's computer; approving it takes the same
	// permission as minting the agent's API key.
	ScopeAgent = "agent"
)

// SupportedScopes are the scopes a client may register and request.
var SupportedScopes = []string{ScopeMCP, ScopeOfflineAccess, ScopeAgent}

// defaultScopes are what a registration that names no scope gets. Never
// ScopeAgent: a client has to ask for it.
var defaultScopes = []string{ScopeMCP, ScopeOfflineAccess}

var (
	supportedGrantTypes  = []string{"authorization_code", "refresh_token"}
	supportedAuthMethods = []string{"none", "client_secret_basic", "client_secret_post"}
)

// Client is a registered OAuth client.
type Client struct {
	ID string
	// SecretHash is the bcrypt hash of the client secret; nil for a public
	// client (token_endpoint_auth_method "none"). The secret itself is shown
	// once, at registration, and never stored.
	SecretHash              []byte
	Name                    string
	RedirectURIs            []string
	GrantTypes              []string
	ResponseTypes           []string
	Scopes                  []string
	TokenEndpointAuthMethod string
	CreatedAt               time.Time
}

// IsPublic reports whether the client has no secret.
func (c *Client) IsPublic() bool { return c.TokenEndpointAuthMethod == "none" }

// ClientRepository persists registered clients.
type ClientRepository interface {
	Create(ctx context.Context, c *Client) error
}

// ErrClientNotFound is returned when no client has the given id.
var ErrClientNotFound = errors.New("oauth: client not found")

// RegistrationRequest is the client metadata a DCR request carries (RFC 7591
// §2). Metadata the server does not understand is ignored, as §2 requires.
type RegistrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
}

// RegistrationError is an RFC 7591 §3.2.2 error.
type RegistrationError struct {
	Code        string
	Description string
}

func (e *RegistrationError) Error() string { return e.Code + ": " + e.Description }

func badMetadata(format string, a ...any) error {
	return &RegistrationError{Code: ErrInvalidClientMetadata, Description: fmt.Sprintf(format, a...)}
}

func badRedirect(format string, a ...any) error {
	return &RegistrationError{Code: ErrInvalidRedirectURI, Description: fmt.Sprintf(format, a...)}
}

// ValidateRegistration checks req and returns the client to store (without
// ID, secret or timestamps), filling RFC 7591 defaults. allowlist is the
// operator's list of exact non-loopback redirect URIs; loopback redirect URIs
// (RFC 8252 native apps) are always allowed. Any other redirect URI is
// refused, so a phishing client cannot register an arbitrary callback.
func ValidateRegistration(req RegistrationRequest, allowlist []string) (*Client, error) {
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > MaxRedirectURIs {
		return nil, badRedirect("redirect_uris must list 1 to %d URIs", MaxRedirectURIs)
	}
	for _, uri := range req.RedirectURIs {
		if err := validateRedirectURI(uri, allowlist); err != nil {
			return nil, err
		}
	}

	c := &Client{
		Name:                    strings.TrimSpace(req.ClientName),
		RedirectURIs:            req.RedirectURIs,
		GrantTypes:              req.GrantTypes,
		ResponseTypes:           req.ResponseTypes,
		TokenEndpointAuthMethod: req.TokenEndpointAuthMethod,
		Scopes:                  strings.Fields(req.Scope),
	}
	if utf8.RuneCountInString(c.Name) > MaxClientNameRunes {
		return nil, badMetadata("client_name must be at most %d characters", MaxClientNameRunes)
	}
	// The consent page shows the name: no line breaks or invisible
	// formatting (bidi overrides) to disguise it.
	if strings.IndexFunc(c.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return nil, badMetadata("client_name must not contain control or formatting characters")
	}
	if len(c.GrantTypes) == 0 {
		c.GrantTypes = []string{"authorization_code"}
	}
	for _, g := range c.GrantTypes {
		if !slices.Contains(supportedGrantTypes, g) {
			return nil, badMetadata("unsupported grant_type %q", g)
		}
	}
	if !slices.Contains(c.GrantTypes, "authorization_code") {
		return nil, badMetadata("grant_types must include authorization_code")
	}
	if len(c.ResponseTypes) == 0 {
		c.ResponseTypes = []string{"code"}
	}
	if len(c.ResponseTypes) != 1 || c.ResponseTypes[0] != "code" {
		return nil, badMetadata("response_types must be [\"code\"]")
	}
	if c.TokenEndpointAuthMethod == "" {
		c.TokenEndpointAuthMethod = "client_secret_basic"
	}
	if !slices.Contains(supportedAuthMethods, c.TokenEndpointAuthMethod) {
		return nil, badMetadata("unsupported token_endpoint_auth_method %q", c.TokenEndpointAuthMethod)
	}
	if len(c.Scopes) == 0 {
		c.Scopes = slices.Clone(defaultScopes)
	}
	for _, s := range c.Scopes {
		if !slices.Contains(SupportedScopes, s) {
			return nil, badMetadata("unsupported scope %q", s)
		}
	}
	return c, nil
}

// parseRedirectURI checks the shape every redirect URI must have and
// returns the parsed URL.
func parseRedirectURI(raw string) (*url.URL, error) {
	if len(raw) > MaxRedirectURILen {
		return nil, badRedirect("redirect URI longer than %d bytes", MaxRedirectURILen)
	}
	// "#" also catches an empty fragment, which url.URL does not record.
	if strings.ContainsAny(raw, "#*") {
		return nil, badRedirect("redirect URI %q must not contain a fragment or wildcard", raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, badRedirect("redirect URI %q must be an absolute http(s) URL without userinfo", raw)
	}
	return u, nil
}

func validateRedirectURI(raw string, allowlist []string) error {
	u, err := parseRedirectURI(raw)
	if err != nil {
		return err
	}
	if IsLoopbackHost(u.Hostname()) {
		return nil
	}
	if u.Scheme != "https" {
		return badRedirect("redirect URI %q must use https (http only on loopback)", raw)
	}
	if !slices.Contains(allowlist, raw) {
		return badRedirect("redirect URI %q is not on this server's allow-list", raw)
	}
	return nil
}

// ValidateRedirectURIAllowlistEntry checks that raw can be an entry of the
// operator's redirect URI allowlist: an exact non-loopback https URL that
// validateRedirectURI accepts when listed. Loopback redirect URIs are always
// allowed, so listing one is a mistake and is rejected. The error is a
// *RegistrationError carrying the RFC 7591 redirect-URI description.
func ValidateRedirectURIAllowlistEntry(raw string) error {
	u, err := parseRedirectURI(raw)
	if err != nil {
		return err
	}
	if IsLoopbackHost(u.Hostname()) {
		return badRedirect("allowlist entry %q is loopback: loopback redirects are always allowed", raw)
	}
	if u.Scheme != "https" {
		return badRedirect("allowlist entry %q must use https", raw)
	}
	return nil
}

// IsLoopbackHost reports whether host (without port or brackets) is
// "localhost" or a loopback IP.
func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
