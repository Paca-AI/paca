package oauthsvc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ory/fosite"
	"github.com/ory/fosite/storage"
)

// lostRaceStore is a store on which another exchange consumes the code between
// fosite's check and the consume step.
type lostRaceStore struct {
	*storage.MemoryStore
	revokeErr error
	revoked   []string
}

func (s *lostRaceStore) InvalidateAuthorizeCodeSession(context.Context, string) error {
	return fosite.ErrInvalidatedAuthorizeCode
}

func (s *lostRaceStore) RevokeAccessToken(_ context.Context, id string) error {
	s.revoked = append(s.revoked, "access:"+id)
	return s.revokeErr
}

func (s *lostRaceStore) RevokeRefreshToken(_ context.Context, id string) error {
	s.revoked = append(s.revoked, "refresh:"+id)
	return nil
}

// GHSA-q6g7-6rw4-r4ff, MED-05: the exchange that loses the race for its code
// is a replay: invalid_grant, no tokens, and the code's grant is revoked.
func TestNewAccessResponse_LostCodeRaceIsAReplay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		revokeErr error
		want      *fosite.RFC6749Error
	}{
		{name: "revoked", want: fosite.ErrInvalidGrant},
		{name: "revocation failed", revokeErr: errors.New("db down"), want: fosite.ErrServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			_, mem := newTestProvider(t, testConfig())
			store := &lostRaceStore{MemoryStore: mem, revokeErr: tc.revokeErr}
			p, err := NewProvider(testPublicURL, testConfig(), store)
			if err != nil {
				t.Fatal(err)
			}
			q := authorizeQuery(nil)
			ar, err := p.NewAuthorizeRequest(ctx, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
			if err != nil {
				t.Fatal(err)
			}
			ar.GrantScope(ScopeMCP)
			ar.GrantScope(ScopeOfflineAccess)
			aresp, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: "u"})
			if err != nil {
				t.Fatal(err)
			}
			form := url.Values{
				"grant_type": {"authorization_code"}, "client_id": {"claude"}, "code": {aresp.GetCode()},
				"redirect_uri": {testRedirect}, "code_verifier": {testVerifier},
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req, err := p.NewAccessRequest(ctx, r, &fosite.DefaultSession{})
			if err != nil {
				t.Fatal(err)
			}

			resp, err := p.NewAccessResponse(ctx, req)
			if resp != nil {
				t.Fatal("the losing exchange got tokens")
			}
			if got := fosite.ErrorToRFC6749Error(err).ErrorField; got != tc.want.ErrorField {
				t.Fatalf("error = %q, want %q", got, tc.want.ErrorField)
			}
			want := "access:" + ar.GetID() + " refresh:" + ar.GetID()
			if got := strings.Join(store.revoked, " "); got != want {
				t.Fatalf("revoked %q, want %q", got, want)
			}
		})
	}
}
