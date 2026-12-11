package postgres

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ory/fosite"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

// These tests need no database: they cover the client mapping, the row
// encoding and the transaction plumbing. oauth_store_pg_test.go runs the
// storage contract against Postgres.

var testAudience = []string{"https://paca.example.com/mcp"}

func TestFositeClient_MapsRegisteredMetadata(t *testing.T) {
	c := &oauthdom.Client{
		ID:                      "c1",
		SecretHash:              []byte("$2a$10$hash"),
		RedirectURIs:            []string{"https://claude.ai/api/mcp/auth_callback"},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		Scopes:                  []string{"mcp", "offline_access"},
		TokenEndpointAuthMethod: "client_secret_post",
	}
	got := fositeClient(c, testAudience)

	if got.GetID() != "c1" || string(got.GetHashedSecret()) != "$2a$10$hash" || got.IsPublic() {
		t.Fatalf("id/secret/public = %q/%q/%v", got.GetID(), got.GetHashedSecret(), got.IsPublic())
	}
	if !slices.Equal(got.GetRedirectURIs(), c.RedirectURIs) || !slices.Equal(got.GetGrantTypes(), c.GrantTypes) ||
		!slices.Equal(got.GetResponseTypes(), c.ResponseTypes) || !slices.Equal(got.GetScopes(), c.Scopes) {
		t.Fatalf("metadata not carried over: %+v", got)
	}
	// Every client may ask for exactly the MCP resource as audience.
	if !slices.Equal(got.GetAudience(), testAudience) {
		t.Fatalf("audience = %v", got.GetAudience())
	}
	// fosite enforces the registered auth method only on an OpenIDConnectClient
	// (client_authentication.go); a plain DefaultClient would accept any.
	oidc, ok := got.(fosite.OpenIDConnectClient)
	if !ok || oidc.GetTokenEndpointAuthMethod() != "client_secret_post" {
		t.Fatalf("token endpoint auth method not enforced: %T", got)
	}
}

func TestFositeClient_PublicClientHasNoSecret(t *testing.T) {
	got := fositeClient(&oauthdom.Client{ID: "p", TokenEndpointAuthMethod: "none"}, testAudience)
	if !got.IsPublic() || got.GetHashedSecret() != nil {
		t.Fatalf("public = %v, secret = %q", got.IsPublic(), got.GetHashedSecret())
	}
}

// newTestRequester builds a requester the way fosite hands one to storage:
// a sanitized form and a DefaultSession whose subject is the account ID.
func newTestRequester(subject string) *fosite.Request {
	now := time.Now().UTC().Round(time.Second)
	sess := &fosite.DefaultSession{Subject: subject}
	sess.SetExpiresAt(fosite.AuthorizeCode, now.Add(5*time.Minute))
	sess.SetExpiresAt(fosite.AccessToken, now.Add(time.Hour))
	sess.SetExpiresAt(fosite.RefreshToken, now.Add(720*time.Hour))
	return &fosite.Request{
		ID:                "req-1",
		RequestedAt:       now,
		Client:            &fosite.DefaultClient{ID: "c1"},
		RequestedScope:    fosite.Arguments{"mcp", "offline_access"},
		GrantedScope:      fosite.Arguments{"mcp"},
		RequestedAudience: fosite.Arguments{"https://paca.example.com/mcp", "https://other.example.com"},
		GrantedAudience:   fosite.Arguments{"https://paca.example.com/mcp"},
		Form:              url.Values{"code_challenge": {"abc"}, "code_challenge_method": {"S256"}},
		Session:           sess,
	}
}

func TestOAuthTokenRow_RoundTripsTheRequester(t *testing.T) {
	account := uuid.New()
	req := newTestRequester(account.String())

	row, err := toOAuthTokenRow(oauthKindRefresh, "sig", req)
	if err != nil {
		t.Fatal(err)
	}
	if row.Kind != oauthKindRefresh || row.Signature != "sig" || row.RequestID != "req-1" || row.ClientID != "c1" ||
		row.AccountID != account {
		t.Fatalf("row keys = %+v", row)
	}
	// expires_at is the expiry of this kind of token, so cleanup can use it.
	if want := req.Session.GetExpiresAt(fosite.RefreshToken); !row.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", row.ExpiresAt, want)
	}

	client := &fosite.DefaultClient{ID: "c1"}
	got, err := row.requester(client, &fosite.DefaultSession{})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetID() != "req-1" || got.GetClient() != client || !got.GetRequestedAt().Equal(req.RequestedAt) ||
		!slices.Equal(got.GetRequestedScopes(), req.RequestedScope) || !slices.Equal(got.GetGrantedScopes(), req.GrantedScope) ||
		!slices.Equal(got.GetRequestedAudience(), req.RequestedAudience) || !slices.Equal(got.GetGrantedAudience(), req.GrantedAudience) ||
		got.GetRequestForm().Get("code_challenge") != "abc" {
		t.Fatalf("requester = %+v", got)
	}
	sess := got.GetSession().(*fosite.DefaultSession)
	if sess.Subject != account.String() || !sess.GetExpiresAt(fosite.AccessToken).Equal(req.Session.GetExpiresAt(fosite.AccessToken)) {
		t.Fatalf("session = %+v", sess)
	}
}

func TestOAuthTokenRow_ExpiryFollowsTheKind(t *testing.T) {
	req := newTestRequester(uuid.NewString())
	for kind, tt := range map[string]fosite.TokenType{
		oauthKindCode: fosite.AuthorizeCode, oauthKindPKCE: fosite.AuthorizeCode,
		oauthKindAccess: fosite.AccessToken, oauthKindRefresh: fosite.RefreshToken,
	} {
		row, err := toOAuthTokenRow(kind, "s", req)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !row.ExpiresAt.Equal(req.Session.GetExpiresAt(tt)) {
			t.Errorf("%s: expires_at = %v, want the %s expiry", kind, row.ExpiresAt, tt)
		}
	}
}

func TestOAuthTokenRow_RequiresAnAccountSubject(t *testing.T) {
	// Every grant belongs to a Paca user; a token with no (or a bogus) subject
	// must never be stored.
	for _, subject := range []string{"", "alice", "not-a-uuid"} {
		if _, err := toOAuthTokenRow(oauthKindAccess, "s", newTestRequester(subject)); err == nil {
			t.Errorf("subject %q: want an error", subject)
		}
	}
	noSession := newTestRequester(uuid.NewString())
	noSession.Session = nil
	if _, err := toOAuthTokenRow(oauthKindAccess, "s", noSession); err == nil {
		t.Error("nil session: want an error")
	}
}

func TestOAuthTokenRow_RequiresAnExpiry(t *testing.T) {
	// A row without expiry could never be cleaned up and would read as valid
	// forever to anything that trusted expires_at.
	req := newTestRequester(uuid.NewString())
	req.Session.(*fosite.DefaultSession).ExpiresAt = nil
	if _, err := toOAuthTokenRow(oauthKindAccess, "s", req); err == nil {
		t.Fatal("want an error for a session without expiry")
	}
}

func TestOAuthTokenRow_RejectsAnUnknownKind(t *testing.T) {
	if _, err := toOAuthTokenRow("id_token", "s", newTestRequester(uuid.NewString())); err == nil {
		t.Fatal("want an error for an unknown kind")
	}
}

func TestOAuthStore_RefusesClientAssertions(t *testing.T) {
	// Only none / client_secret_basic / client_secret_post are registered, so
	// a JWT client assertion is never valid here: fail closed.
	s := NewOAuthStore(nil, testAudience)
	if err := s.ClientAssertionJWTValid(t.Context(), "jti"); err == nil {
		t.Error("ClientAssertionJWTValid: want an error")
	}
	if err := s.SetClientAssertionJWT(t.Context(), "jti", time.Now()); err == nil {
		t.Error("SetClientAssertionJWT: want an error")
	}
}

// The transaction plumbing (fosite's storage.Transactional) is driver-agnostic,
// so SQLite exercises it without Postgres.
func TestOAuthStore_TransactionCommitsAndRollsBack(t *testing.T) {
	db := openTxTestDB(t)
	s := NewOAuthStore(db, testAudience)
	count := func() (n int) {
		if err := db.GetContext(t.Context(), &n, "SELECT COUNT(*) FROM tx_values"); err != nil {
			t.Fatal(err)
		}
		return n
	}
	insert := func(ctx context.Context, v string) {
		if _, err := s.q(ctx).ExecContext(ctx, "INSERT INTO tx_values(v) VALUES (?)", v); err != nil {
			t.Fatal(err)
		}
	}

	ctx, err := s.BeginTX(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	insert(ctx, "rolled back")
	if err := s.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("after rollback: %d rows", n)
	}

	ctx, err = s.BeginTX(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	insert(ctx, "committed")
	if err := s.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("after commit: %d rows", n)
	}
}

func TestOAuthStore_CommitWithoutTransactionFails(t *testing.T) {
	s := NewOAuthStore(sqlx.NewDb(nil, "pgx"), testAudience)
	if err := s.Commit(t.Context()); err == nil {
		t.Error("Commit: want an error without BeginTX")
	}
	if err := s.Rollback(t.Context()); err == nil {
		t.Error("Rollback: want an error without BeginTX")
	}
}

func TestOAuthStore_RequesterNeedsASession(t *testing.T) {
	row, err := toOAuthTokenRow(oauthKindAccess, "s", newTestRequester(uuid.NewString()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := row.requester(&fosite.DefaultClient{}, nil); err == nil || errors.Is(err, fosite.ErrNotFound) {
		t.Fatalf("err = %v, want a non-NotFound error", err)
	}
}
