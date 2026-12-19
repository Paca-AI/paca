package oauthsvc

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/ory/fosite"
)

// errInvalidTarget is RFC 8707's invalid_target; fosite has no constant.
func errInvalidTarget(hint string) *fosite.RFC6749Error {
	return &fosite.RFC6749Error{
		ErrorField:       "invalid_target",
		DescriptionField: "The requested resource is invalid, missing, unknown, or malformed.",
		HintField:        hint,
		CodeField:        http.StatusBadRequest,
	}
}

// CheckAuthorizeRequest applies the rules fosite does not enforce when it
// parses an authorize request: PKCE (fosite checks it only at
// NewAuthorizeResponse, after the user has consented) and the RFC 8707
// resource indicator (fosite reads `audience`, not `resource`). It is called
// on a request NewAuthorizeRequest accepted, by /oauth/authorize and again
// by the consent API, so both agree on what is issuable.
func CheckAuthorizeRequest(ar fosite.AuthorizeRequester, publicURL string) error {
	form := ar.GetRequestForm()
	if form.Get("code_challenge") == "" {
		return fosite.ErrInvalidRequest.WithHint("A PKCE code_challenge is required.")
	}
	// Absent method means "plain" (RFC 7636 4.3): refuse it too.
	if form.Get("code_challenge_method") != "S256" {
		return fosite.ErrInvalidRequest.WithHint("Only the S256 code_challenge_method is supported.")
	}
	res := form["resource"]
	if len(res) != 1 || !sameResource(res[0], Resource(publicURL)) {
		return errInvalidTarget("Send exactly one resource parameter naming this server's MCP endpoint.")
	}
	return nil
}

// sameResource compares a client's resource URI with the canonical one:
// scheme and host case-insensitively, the path exactly, and nothing else.
func sameResource(got, want string) bool {
	// "#" also catches an empty trailing fragment, which url.URL does not record.
	if strings.Contains(got, "#") {
		return false
	}
	g, err := url.Parse(got)
	if err != nil {
		return false
	}
	w, err := url.Parse(want)
	if err != nil {
		return false
	}
	if g.Opaque != "" || g.User != nil || g.RawQuery != "" || g.ForceQuery || g.Fragment != "" {
		return false
	}
	return strings.EqualFold(g.Scheme, w.Scheme) && strings.EqualFold(g.Host, w.Host) && g.EscapedPath() == w.EscapedPath()
}

// CheckTokenResource applies RFC 8707 to a token request. `resource` is
// optional there (the audience granted at /authorize carries over), but when
// sent it must be exactly the MCP endpoint, once: a client cannot use the
// token endpoint to ask for a different audience. form is the request body.
func CheckTokenResource(form url.Values, publicURL string) error {
	res, sent := form["resource"]
	if !sent {
		return nil
	}
	if len(res) != 1 || !sameResource(res[0], Resource(publicURL)) {
		return errInvalidTarget("Send at most one resource parameter naming this server's MCP endpoint.")
	}
	return nil
}
