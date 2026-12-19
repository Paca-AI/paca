package oauthsvc

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ory/fosite"
)

// request parses q the way /authorize does and returns fosite's requester.
func parsedRequest(t *testing.T, q url.Values) fosite.AuthorizeRequester {
	t.Helper()
	p, _ := newTestProvider(t, testConfig())
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	ar, err := p.NewAuthorizeRequest(r.Context(), r)
	if err != nil {
		t.Fatalf("NewAuthorizeRequest: %v", err)
	}
	return ar
}

func withResource(vals ...string) func(url.Values) {
	return func(q url.Values) { q["resource"] = vals }
}

func TestCheckAuthorizeRequest(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(url.Values)
		wantErr string // "" = accepted
	}{
		{"valid", withResource(testResource), ""},
		{"scheme and host are case-insensitive", withResource("HTTPS://Paca.Example.COM/mcp"), ""},
		{"missing code_challenge", func(q url.Values) { q.Del("code_challenge"); q["resource"] = []string{testResource} }, "invalid_request"},
		{"empty code_challenge", func(q url.Values) { q.Set("code_challenge", ""); q["resource"] = []string{testResource} }, "invalid_request"},
		{"plain method", func(q url.Values) { q.Set("code_challenge_method", "plain"); q["resource"] = []string{testResource} }, "invalid_request"},
		{"missing method (defaults to plain)", func(q url.Values) { q.Del("code_challenge_method"); q["resource"] = []string{testResource} }, "invalid_request"},
		{"lowercase s256", func(q url.Values) { q.Set("code_challenge_method", "s256"); q["resource"] = []string{testResource} }, "invalid_request"},
		{"missing resource", nil, "invalid_target"},
		{"empty resource", withResource(""), "invalid_target"},
		{"wrong host", withResource("https://evil.example.com/mcp"), "invalid_target"},
		{"wrong path", withResource("https://paca.example.com/other"), "invalid_target"},
		{"sub-path", withResource("https://paca.example.com/mcp/admin"), "invalid_target"},
		{"trailing slash", withResource("https://paca.example.com/mcp/"), "invalid_target"},
		{"http scheme", withResource("http://paca.example.com/mcp"), "invalid_target"},
		{"query on resource", withResource("https://paca.example.com/mcp?x=1"), "invalid_target"},
		{"fragment on resource", withResource("https://paca.example.com/mcp#x"), "invalid_target"},
		{"empty fragment on resource", withResource("https://paca.example.com/mcp#"), "invalid_target"},
		{"userinfo on resource", withResource("https://u@paca.example.com/mcp"), "invalid_target"},
		{"resource given twice", withResource(testResource, testResource), "invalid_target"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ar := parsedRequest(t, authorizeQuery(tc.mutate))
			err := CheckAuthorizeRequest(ar, testPublicURL)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want %s, got accepted", tc.wantErr)
			}
			if got := fosite.ErrorToRFC6749Error(err).ErrorField; got != tc.wantErr {
				t.Errorf("error = %q, want %q", got, tc.wantErr)
			}
			if strings.Contains(err.Error(), "ory_") {
				t.Errorf("error leaks token-like text: %v", err)
			}
		})
	}
}

func TestCheckTokenResourceEmptyFragment(t *testing.T) {
	err := CheckTokenResource(url.Values{"resource": []string{testResource + "#"}}, testPublicURL)
	if err == nil {
		t.Fatal("want invalid_target for empty fragment on token resource, got nil")
	}
	if got := fosite.ErrorToRFC6749Error(err).ErrorField; got != "invalid_target" {
		t.Fatalf("error = %q, want invalid_target", got)
	}
}
