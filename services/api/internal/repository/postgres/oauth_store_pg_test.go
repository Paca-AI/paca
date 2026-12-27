package postgres

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ory/fosite"
	"golang.org/x/crypto/bcrypt"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

// The fosite storage contract against Postgres. Skipped without
// PACA_TEST_PG_DSN, like every other Postgres-backed test.

type oauthStoreFx struct {
	db       *sqlx.DB
	store    *OAuthStore
	clientID string
	account  uuid.UUID
}

func newOAuthStoreFx(t *testing.T) *oauthStoreFx {
	t.Helper()
	db := newIAMPGTestDB(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	c := &oauthdom.Client{
		ID: uuid.NewString(), SecretHash: hash, Name: "Claude",
		RedirectURIs:  []string{"https://claude.ai/api/mcp/auth_callback"},
		GrantTypes:    []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"}, Scopes: []string{"mcp", "offline_access"},
		TokenEndpointAuthMethod: "client_secret_basic", CreatedAt: time.Now().UTC(),
	}
	if err := NewOAuthClientRepository(db).Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return &oauthStoreFx{db: db, store: NewOAuthStore(db, testAudience), clientID: c.ID, account: newIAMFx(t, db).user(false)}
}

// requester is a grant of fx's client to fx's account, under request ID id.
func (fx *oauthStoreFx) requester(id string) *fosite.Request {
	r := newTestRequester(fx.account.String())
	r.ID = id
	r.Client = &fosite.DefaultClient{ID: fx.clientID}
	return r
}

func (fx *oauthStoreFx) count(t *testing.T, kind, requestID string) (n int) {
	t.Helper()
	if err := fx.db.GetContext(t.Context(), &n,
		`SELECT COUNT(*) FROM oauth_tokens WHERE kind = $1 AND request_id = $2`, kind, requestID); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOAuthStorePG_GetClientLoadsMetadataAndBcryptHash(t *testing.T) {
	fx := newOAuthStoreFx(t)
	c, err := fx.store.GetClient(t.Context(), fx.clientID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.GetRedirectURIs(), []string{"https://claude.ai/api/mcp/auth_callback"}) ||
		!slices.Equal(c.GetScopes(), []string{"mcp", "offline_access"}) || c.IsPublic() ||
		!slices.Equal(c.GetAudience(), testAudience) {
		t.Fatalf("client = %+v", c)
	}
	// fosite compares the client secret with its BCrypt hasher.
	if err := (&fosite.BCrypt{}).Compare(t.Context(), c.GetHashedSecret(), []byte("s3cret")); err != nil {
		t.Fatalf("right secret rejected: %v", err)
	}
	if err := (&fosite.BCrypt{}).Compare(t.Context(), c.GetHashedSecret(), []byte("wrong")); err == nil {
		t.Fatal("wrong secret accepted")
	}

	if _, err := fx.store.GetClient(t.Context(), "unknown"); !errors.Is(err, fosite.ErrNotFound) {
		t.Fatalf("unknown client: err = %v, want ErrNotFound", err)
	}
}

func TestOAuthStorePG_CreateGetDeletePerKind(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	type kindOps struct {
		create func(context.Context, string, fosite.Requester) error
		get    func(context.Context, string, fosite.Session) (fosite.Requester, error)
		del    func(context.Context, string) error
	}
	s := fx.store
	for kind, ops := range map[string]kindOps{
		oauthKindPKCE:   {s.CreatePKCERequestSession, s.GetPKCERequestSession, s.DeletePKCERequestSession},
		oauthKindAccess: {s.CreateAccessTokenSession, s.GetAccessTokenSession, s.DeleteAccessTokenSession},
		oauthKindRefresh: {func(ctx context.Context, sig string, r fosite.Requester) error {
			return s.CreateRefreshTokenSession(ctx, sig, "access-sig", r)
		}, s.GetRefreshTokenSession, s.DeleteRefreshTokenSession},
	} {
		t.Run(kind, func(t *testing.T) {
			if err := ops.create(ctx, "sig-"+kind, fx.requester("req-"+kind)); err != nil {
				t.Fatal(err)
			}
			got, err := ops.get(ctx, "sig-"+kind, &fosite.DefaultSession{})
			if err != nil {
				t.Fatal(err)
			}
			if got.GetID() != "req-"+kind || got.GetClient().GetID() != fx.clientID ||
				got.GetSession().GetSubject() != fx.account.String() ||
				!slices.Equal(got.GetGrantedScopes(), []string{"mcp"}) ||
				!slices.Equal(got.GetGrantedAudience(), testAudience) {
				t.Fatalf("requester = %+v", got)
			}
			if err := ops.del(ctx, "sig-"+kind); err != nil {
				t.Fatal(err)
			}
			if _, err := ops.get(ctx, "sig-"+kind, &fosite.DefaultSession{}); !errors.Is(err, fosite.ErrNotFound) {
				t.Fatalf("after delete: err = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestOAuthStorePG_CodeAndPKCEShareASignature(t *testing.T) {
	// fosite stores the PKCE request under the authorization code's signature
	// (handler/pkce/handler.go), so both rows must coexist.
	fx := newOAuthStoreFx(t)
	if err := fx.store.CreateAuthorizeCodeSession(t.Context(), "code-sig", fx.requester("r")); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.CreatePKCERequestSession(t.Context(), "code-sig", fx.requester("r")); err != nil {
		t.Fatalf("PKCE row with the code's signature: %v", err)
	}
}

func TestOAuthStorePG_UsedCodeReturnsRequesterAndInvalidated(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	if err := fx.store.CreateAuthorizeCodeSession(ctx, "code-sig", fx.requester("req-code")); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.GetAuthorizeCodeSession(ctx, "code-sig", &fosite.DefaultSession{}); err != nil {
		t.Fatalf("fresh code: %v", err)
	}
	if err := fx.store.InvalidateAuthorizeCodeSession(ctx, "code-sig"); err != nil {
		t.Fatal(err)
	}
	// fosite needs the requester to revoke the tokens issued from the code.
	got, err := fx.store.GetAuthorizeCodeSession(ctx, "code-sig", &fosite.DefaultSession{})
	if !errors.Is(err, fosite.ErrInvalidatedAuthorizeCode) || got == nil || got.GetID() != "req-code" {
		t.Fatalf("used code: req = %v, err = %v", got, err)
	}
	// Consuming is single-use: neither a used code nor an unknown one can be.
	for _, sig := range []string{"code-sig", "unknown"} {
		if err := fx.store.InvalidateAuthorizeCodeSession(ctx, sig); !errors.Is(err, fosite.ErrInvalidatedAuthorizeCode) {
			t.Fatalf("consume %q: err = %v, want ErrInvalidatedAuthorizeCode", sig, err)
		}
	}
}

func TestOAuthStorePG_RotateRetiresTheRefreshTokenOnce(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	if err := fx.store.CreateAccessTokenSession(ctx, "at-1", fx.requester("fam")); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.CreateRefreshTokenSession(ctx, "rt-1", "at-1", fx.requester("fam")); err != nil {
		t.Fatal(err)
	}

	if err := fx.store.RotateRefreshToken(ctx, "fam", "rt-1"); err != nil {
		t.Fatal(err)
	}
	// The old refresh token stays, inactive, so a replay is detected.
	got, err := fx.store.GetRefreshTokenSession(ctx, "rt-1", &fosite.DefaultSession{})
	if !errors.Is(err, fosite.ErrInactiveToken) || got == nil || got.GetID() != "fam" {
		t.Fatalf("rotated token: req = %v, err = %v", got, err)
	}
	if n := fx.count(t, oauthKindAccess, "fam"); n != 0 {
		t.Fatalf("family access tokens after rotation = %d, want 0", n)
	}
	// A second, concurrent rotation of the same token must not succeed.
	if err := fx.store.RotateRefreshToken(ctx, "fam", "rt-1"); !errors.Is(err, fosite.ErrSerializationFailure) {
		t.Fatalf("second rotation: err = %v, want ErrSerializationFailure", err)
	}
}

func TestOAuthStorePG_RevokeRemovesOnlyThatFamily(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	for _, fam := range []string{"a", "b"} {
		if err := fx.store.CreateAccessTokenSession(ctx, "at-"+fam, fx.requester(fam)); err != nil {
			t.Fatal(err)
		}
		if err := fx.store.CreateRefreshTokenSession(ctx, "rt-"+fam, "at-"+fam, fx.requester(fam)); err != nil {
			t.Fatal(err)
		}
	}
	if err := fx.store.RevokeRefreshToken(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.RevokeAccessToken(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if fx.count(t, oauthKindAccess, "a")+fx.count(t, oauthKindRefresh, "a") != 0 {
		t.Fatal("family a not revoked")
	}
	if fx.count(t, oauthKindAccess, "b") != 1 || fx.count(t, oauthKindRefresh, "b") != 1 {
		t.Fatal("family b was touched")
	}
}

func TestOAuthStorePG_RollbackDiscardsTheRotation(t *testing.T) {
	fx := newOAuthStoreFx(t)
	if err := fx.store.CreateRefreshTokenSession(t.Context(), "rt", "at", fx.requester("fam")); err != nil {
		t.Fatal(err)
	}
	ctx, err := fx.store.BeginTX(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.store.RotateRefreshToken(ctx, "fam", "rt"); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.GetRefreshTokenSession(t.Context(), "rt", &fosite.DefaultSession{}); err != nil {
		t.Fatalf("after rollback the token should still be active: %v", err)
	}
}

func TestOAuthStorePG_DeletingTheUserDeletesTheGrants(t *testing.T) {
	fx := newOAuthStoreFx(t)
	if err := fx.store.CreateAccessTokenSession(t.Context(), "at", fx.requester("fam")); err != nil {
		t.Fatal(err)
	}
	pgExec(t, fx.db, `DELETE FROM users WHERE id = $1`, fx.account)
	if n := fx.count(t, oauthKindAccess, "fam"); n != 0 {
		t.Fatalf("tokens left after the user was deleted: %d", n)
	}
}

func TestOAuthStorePG_StoresTheSignatureAndTheSanitizedFormAsGiven(t *testing.T) {
	// The store writes the signature fosite passes and the form fosite already
	// sanitized, nothing more. The end-to-end "no token anywhere in the table"
	// check runs real fosite flows in service/oauth's provider tests.
	fx := newOAuthStoreFx(t)
	if err := fx.store.CreatePKCERequestSession(t.Context(), "the-signature", fx.requester("fam")); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Signature string `db:"signature"`
		Keys      string `db:"keys"`
	}
	if err := fx.db.GetContext(t.Context(), &row, `
		SELECT signature, (SELECT string_agg(k, ' ' ORDER BY k) FROM jsonb_object_keys(form_data) k) AS keys
		FROM oauth_tokens WHERE request_id = 'fam'`); err != nil {
		t.Fatal(err)
	}
	if row.Signature != "the-signature" || row.Keys != "code_challenge code_challenge_method" {
		t.Fatalf("row = %+v", row)
	}
}

func TestOAuthStorePG_TouchAccessTokenIsThrottledToOncePerMinute(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	if err := fx.store.CreateAccessTokenSession(ctx, "sig-touch", fx.requester("req-touch")); err != nil {
		t.Fatal(err)
	}
	lastUsed := func() (v sql.NullTime) {
		t.Helper()
		if err := fx.db.GetContext(ctx, &v,
			`SELECT last_used_at FROM oauth_tokens WHERE kind = $1 AND request_id = 'req-touch'`, oauthKindAccess); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if lastUsed().Valid {
		t.Fatal("last_used_at set before any use")
	}

	if err := fx.store.TouchAccessToken(ctx, "req-touch"); err != nil {
		t.Fatal(err)
	}
	first := lastUsed()
	if !first.Valid {
		t.Fatal("first use not recorded")
	}

	if err := fx.store.TouchAccessToken(ctx, "req-touch"); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Time.Equal(first.Time) {
		t.Fatalf("touched again within a minute: %v -> %v", first.Time, got.Time)
	}

	if _, err := fx.db.ExecContext(ctx,
		`UPDATE oauth_tokens SET last_used_at = now() - interval '2 minutes' WHERE request_id = 'req-touch'`); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.TouchAccessToken(ctx, "req-touch"); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); time.Since(got.Time) > time.Minute {
		t.Fatalf("stale last_used_at not refreshed: %v", got.Time)
	}
}
