package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"
)

// insertGrant stores an access and a refresh token of one grant, with the
// given expiry offsets from now (negative: already expired).
func (fx *oauthStoreFx) insertGrant(t *testing.T, account uuid.UUID, requestID string, atTTL, rtTTL time.Duration) {
	t.Helper()
	for _, k := range []struct {
		kind string
		ttl  time.Duration
	}{{oauthKindAccess, atTTL}, {oauthKindRefresh, rtTTL}} {
		r := fx.requester(requestID)
		r.Session = sessionExpiring(account.String(), k.kind, time.Now().Add(k.ttl))
		if err := fx.store.create(t.Context(), k.kind, k.kind+"-"+requestID, r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOAuthConnectorsPG_ListsOnlyTheCallersLiveGrants(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	other := newIAMFx(t, fx.db).user(false)

	fx.insertGrant(t, fx.account, "mine", time.Hour, 24*time.Hour)
	fx.insertGrant(t, other, "theirs", time.Hour, 24*time.Hour)

	got, err := fx.store.ListConnectors(ctx, fx.account)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ClientID != fx.clientID || got[0].ClientName != "Claude" {
		t.Fatalf("connectors = %+v, want exactly the caller's one grant", got)
	}
	if len(got[0].Scopes) == 0 || len(got[0].RedirectURIs) != 1 || got[0].CreatedAt.IsZero() || got[0].LastUsedAt != nil {
		t.Errorf("connector fields = %+v", got[0])
	}
	if theirs, _ := fx.store.ListConnectors(ctx, other); len(theirs) != 1 {
		t.Errorf("the other user sees %d connectors, want 1", len(theirs))
	}
}

func TestOAuthConnectorsPG_ExpiredOrRotatedOnlyGrantsAreNotListed(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	fx.insertGrant(t, fx.account, "dead", -time.Hour, -time.Minute)
	if got, _ := fx.store.ListConnectors(ctx, fx.account); len(got) != 0 {
		t.Fatalf("expired grant listed: %+v", got)
	}
	// A refresh token that was rotated away (inactive) is not a live grant.
	fx.insertGrant(t, fx.account, "rotated", -time.Hour, time.Hour)
	if err := fx.store.RotateRefreshToken(ctx, "rotated", oauthKindRefresh+"-rotated"); err != nil {
		t.Fatal(err)
	}
	if got, _ := fx.store.ListConnectors(ctx, fx.account); len(got) != 0 {
		t.Fatalf("rotated-away grant listed: %+v", got)
	}
}

func TestOAuthConnectorsPG_RevokeDeletesTheCallersRowsOnlyAndIsIdempotent(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	other := newIAMFx(t, fx.db).user(false)
	fx.insertGrant(t, fx.account, "mine", time.Hour, 24*time.Hour)
	fx.insertGrant(t, other, "theirs", time.Hour, 24*time.Hour)
	if err := fx.store.CreateAuthorizeCodeSession(ctx, "code-mine", func() fosite.Requester {
		r := fx.requester("mine")
		r.Session = sessionExpiring(fx.account.String(), oauthKindCode, time.Now().Add(time.Minute))
		return r
	}()); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		agents, err := fx.store.RevokeConnector(ctx, fx.account, fx.clientID)
		if err != nil || len(agents) != 0 {
			t.Fatalf("revoke #%d: agents %v, err %v", i+1, agents, err)
		}
	}
	for _, k := range []string{oauthKindAccess, oauthKindRefresh, oauthKindCode} {
		if n := fx.count(t, k, "mine"); n != 0 {
			t.Errorf("%s rows left for the revoked grant: %d", k, n)
		}
	}
	if fx.count(t, oauthKindAccess, "theirs") != 1 || fx.count(t, oauthKindRefresh, "theirs") != 1 {
		t.Error("another user's grant was touched")
	}
	if _, err := fx.store.GetClient(ctx, fx.clientID); err != nil {
		t.Errorf("the client itself must survive a revoke: %v", err)
	}
}

// sessionExpiring is a session for subject whose token of the given row kind
// expires at the given time.
func sessionExpiring(subject, kind string, at time.Time) *fosite.DefaultSession {
	s := &fosite.DefaultSession{Subject: subject}
	s.SetExpiresAt(tokenTypeOf[kind], at.UTC())
	return s
}

// fosite's revocation handler reads tokens with a nil session; the store must
// still return the request (its ID is what revocation deletes by).
func TestOAuthStorePG_RevocationLookupsAcceptANilSession(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	fx.insertGrant(t, fx.account, "g", time.Hour, time.Hour)
	for name, get := range map[string]func() (fosite.Requester, error){
		"access":  func() (fosite.Requester, error) { return fx.store.GetAccessTokenSession(ctx, "access_token-g", nil) },
		"refresh": func() (fosite.Requester, error) { return fx.store.GetRefreshTokenSession(ctx, "refresh_token-g", nil) },
	} {
		req, err := get()
		if err != nil || req.GetID() != "g" || req.GetClient().GetID() != fx.clientID {
			t.Errorf("%s: req, err = %v, %v", name, req, err)
		}
	}
}
