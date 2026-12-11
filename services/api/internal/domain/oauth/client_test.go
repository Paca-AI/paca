package oauthdom

import (
	"strings"
	"testing"
)

var testAllowlist = []string{"https://claude.ai/api/mcp/auth_callback"}

func TestValidateRegistration_AcceptsAllowlistedAndLoopback(t *testing.T) {
	for _, uri := range []string{
		"https://claude.ai/api/mcp/auth_callback",
		"http://localhost:33418/callback",
		"http://127.0.0.1/cb",
		"http://[::1]:8080/cb",
		"https://localhost/cb",
	} {
		c, err := ValidateRegistration(RegistrationRequest{RedirectURIs: []string{uri}}, testAllowlist)
		if err != nil {
			t.Errorf("%s: unexpected error %v", uri, err)
			continue
		}
		if c.RedirectURIs[0] != uri {
			t.Errorf("%s: redirect stored as %q", uri, c.RedirectURIs[0])
		}
	}
}

func TestValidateRegistration_Defaults(t *testing.T) {
	c, err := ValidateRegistration(RegistrationRequest{RedirectURIs: testAllowlist}, testAllowlist)
	if err != nil {
		t.Fatal(err)
	}
	// RFC 7591 §2 defaults.
	if got := strings.Join(c.GrantTypes, " "); got != "authorization_code" {
		t.Errorf("grant_types = %q", got)
	}
	if got := strings.Join(c.ResponseTypes, " "); got != "code" {
		t.Errorf("response_types = %q", got)
	}
	if c.TokenEndpointAuthMethod != "client_secret_basic" {
		t.Errorf("token_endpoint_auth_method = %q", c.TokenEndpointAuthMethod)
	}
	if got := strings.Join(c.Scopes, " "); got != "mcp offline_access" {
		t.Errorf("scopes = %q", got)
	}
}

func TestValidateRegistration_KeepsRequestedMetadata(t *testing.T) {
	c, err := ValidateRegistration(RegistrationRequest{
		RedirectURIs:            testAllowlist,
		ClientName:              "  Claude  ",
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
		Scope:                   "mcp",
	}, testAllowlist)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Claude" || c.TokenEndpointAuthMethod != "none" ||
		strings.Join(c.GrantTypes, " ") != "authorization_code refresh_token" ||
		strings.Join(c.Scopes, " ") != "mcp" {
		t.Errorf("client = %+v", c)
	}
	if !c.IsPublic() {
		t.Error("auth method none must be a public client")
	}
}

func TestValidateRegistration_Rejects(t *testing.T) {
	uris := func(u ...string) []string { return u }
	tooMany := make([]string, MaxRedirectURIs+1)
	for i := range tooMany {
		tooMany[i] = "http://localhost/cb"
	}
	cases := []struct {
		name string
		req  RegistrationRequest
		code string
	}{
		{"no redirect uris", RegistrationRequest{}, ErrInvalidRedirectURI},
		{"too many redirect uris", RegistrationRequest{RedirectURIs: tooMany}, ErrInvalidRedirectURI},
		{"http non-loopback", RegistrationRequest{RedirectURIs: uris("http://claude.ai/api/mcp/auth_callback")}, ErrInvalidRedirectURI},
		{"https not on allowlist", RegistrationRequest{RedirectURIs: uris("https://evil.example/cb")}, ErrInvalidRedirectURI},
		{"allowlisted path prefix only", RegistrationRequest{RedirectURIs: uris("https://claude.ai/api/mcp/auth_callback/x")}, ErrInvalidRedirectURI},
		{"one bad uri among good", RegistrationRequest{RedirectURIs: uris("http://localhost/cb", "https://evil.example/cb")}, ErrInvalidRedirectURI},
		{"fragment", RegistrationRequest{RedirectURIs: uris("http://localhost/cb#x")}, ErrInvalidRedirectURI},
		{"empty fragment", RegistrationRequest{RedirectURIs: uris("http://localhost/cb#")}, ErrInvalidRedirectURI},
		{"userinfo", RegistrationRequest{RedirectURIs: uris("http://user@localhost/cb")}, ErrInvalidRedirectURI},
		{"relative", RegistrationRequest{RedirectURIs: uris("/cb")}, ErrInvalidRedirectURI},
		{"custom scheme", RegistrationRequest{RedirectURIs: uris("myapp://cb")}, ErrInvalidRedirectURI},
		{"javascript", RegistrationRequest{RedirectURIs: uris("javascript:alert(1)")}, ErrInvalidRedirectURI},
		{"wildcard", RegistrationRequest{RedirectURIs: uris("http://localhost/*")}, ErrInvalidRedirectURI},
		{"custom scheme on loopback", RegistrationRequest{RedirectURIs: uris("myapp://localhost/cb")}, ErrInvalidRedirectURI},
		{"ftp on loopback IP", RegistrationRequest{RedirectURIs: uris("ftp://127.0.0.1/cb")}, ErrInvalidRedirectURI},
		{"private IP is not loopback", RegistrationRequest{RedirectURIs: uris("http://10.0.0.1/cb")}, ErrInvalidRedirectURI},
		{"unspecified IP is not loopback", RegistrationRequest{RedirectURIs: uris("http://0.0.0.0/cb")}, ErrInvalidRedirectURI},
		{"control character in name", RegistrationRequest{RedirectURIs: testAllowlist, ClientName: "Claude\nApproved by Paca"}, ErrInvalidClientMetadata},
		{"bidi override in name", RegistrationRequest{RedirectURIs: testAllowlist, ClientName: "Claude \u202eadmin"}, ErrInvalidClientMetadata},
		{"loopback lookalike", RegistrationRequest{RedirectURIs: uris("http://localhost.evil.example/cb")}, ErrInvalidRedirectURI},
		{"too long", RegistrationRequest{RedirectURIs: uris("http://localhost/" + strings.Repeat("a", MaxRedirectURILen))}, ErrInvalidRedirectURI},
		{"name too long", RegistrationRequest{RedirectURIs: testAllowlist, ClientName: strings.Repeat("é", MaxClientNameRunes+1)}, ErrInvalidClientMetadata},
		{"implicit grant", RegistrationRequest{RedirectURIs: testAllowlist, GrantTypes: []string{"implicit"}}, ErrInvalidClientMetadata},
		{"client credentials grant", RegistrationRequest{RedirectURIs: testAllowlist, GrantTypes: []string{"authorization_code", "client_credentials"}}, ErrInvalidClientMetadata},
		{"refresh without code", RegistrationRequest{RedirectURIs: testAllowlist, GrantTypes: []string{"refresh_token"}}, ErrInvalidClientMetadata},
		{"token response type", RegistrationRequest{RedirectURIs: testAllowlist, ResponseTypes: []string{"token"}}, ErrInvalidClientMetadata},
		{"extra response type", RegistrationRequest{RedirectURIs: testAllowlist, ResponseTypes: []string{"code", "id_token"}}, ErrInvalidClientMetadata},
		{"unknown auth method", RegistrationRequest{RedirectURIs: testAllowlist, TokenEndpointAuthMethod: "private_key_jwt"}, ErrInvalidClientMetadata},
		{"unknown scope", RegistrationRequest{RedirectURIs: testAllowlist, Scope: "mcp admin"}, ErrInvalidClientMetadata},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateRegistration(tc.req, testAllowlist)
			re, ok := err.(*RegistrationError)
			if !ok {
				t.Fatalf("err = %v, want *RegistrationError", err)
			}
			if re.Code != tc.code {
				t.Errorf("code = %q, want %q (%s)", re.Code, tc.code, re.Description)
			}
		})
	}
}

// An operator who allow-lists a plain-http URI still cannot open a
// non-loopback http callback: codes would travel in clear text.
func TestValidateRegistration_HTTPOnAllowlistStillRejected(t *testing.T) {
	uri := "http://intranet.example/cb"
	_, err := ValidateRegistration(RegistrationRequest{RedirectURIs: []string{uri}}, []string{uri})
	if re, ok := err.(*RegistrationError); !ok || re.Code != ErrInvalidRedirectURI {
		t.Fatalf("err = %v, want invalid_redirect_uri", err)
	}
}

// A malformed allow-list entry (no host) never makes a hostless URI valid.
func TestValidateRegistration_HostlessOnAllowlistStillRejected(t *testing.T) {
	uri := "https:///cb"
	_, err := ValidateRegistration(RegistrationRequest{RedirectURIs: []string{uri}}, []string{uri})
	if re, ok := err.(*RegistrationError); !ok || re.Code != ErrInvalidRedirectURI {
		t.Fatalf("err = %v, want invalid_redirect_uri", err)
	}
}
