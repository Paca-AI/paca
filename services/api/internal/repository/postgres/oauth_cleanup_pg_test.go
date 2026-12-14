package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

func (fx *oauthStoreFx) newClient(t *testing.T, age time.Duration) string {
	t.Helper()
	c := &oauthdom.Client{
		ID: uuid.NewString(), Name: "c", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"},
		GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"}, Scopes: []string{"mcp"},
		TokenEndpointAuthMethod: "none", CreatedAt: time.Now().UTC().Add(-age),
	}
	if err := NewOAuthClientRepository(fx.db).Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (fx *oauthStoreFx) clientExists(t *testing.T, id string) bool {
	t.Helper()
	var n int
	if err := fx.db.GetContext(t.Context(), &n, `SELECT COUNT(*) FROM oauth_clients WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestOAuthCleanupPG_PurgesTokensExpiredBeforeTheCutoffOnly(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	day := 24 * time.Hour
	fx.insertGrant(t, fx.account, "long-dead", -3*day, -2*day)            // both rows expired days ago
	fx.insertGrant(t, fx.account, "just-expired", -time.Hour, -time.Hour) // inside the grace
	fx.insertGrant(t, fx.account, "live", time.Hour, 30*day)

	n, err := fx.store.PurgeExpiredOAuthTokens(ctx, time.Now().Add(-day), 100)
	if err != nil || n != 2 {
		t.Fatalf("purged = %d, %v, want 2 (the long-dead access and refresh rows)", n, err)
	}
	if fx.count(t, oauthKindAccess, "long-dead")+fx.count(t, oauthKindRefresh, "long-dead") != 0 {
		t.Error("long-dead rows left")
	}
	if fx.count(t, oauthKindAccess, "just-expired") != 1 || fx.count(t, oauthKindRefresh, "live") != 1 {
		t.Error("a row inside the grace, or a live one, was purged")
	}
}

func TestOAuthCleanupPG_PurgeHonoursTheBatchLimit(t *testing.T) {
	fx := newOAuthStoreFx(t)
	day := 24 * time.Hour
	for _, id := range []string{"a", "b", "c"} {
		fx.insertGrant(t, fx.account, id, -3*day, -3*day)
	}
	n, err := fx.store.PurgeExpiredOAuthTokens(t.Context(), time.Now().Add(-day), 4)
	if err != nil || n != 4 {
		t.Fatalf("purged = %d, %v, want the limit 4 of 6 rows", n, err)
	}
	if n, _ := fx.store.PurgeExpiredOAuthTokens(t.Context(), time.Now().Add(-day), 4); n != 2 {
		t.Fatalf("second batch = %d, want the last 2", n)
	}
}

func TestOAuthCleanupPG_OrphanClientsAreOldClientsWithNoTokenRows(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	day := 24 * time.Hour
	// An old client that still holds a grant: old enough to go, but not an orphan.
	held := fx.newClient(t, 3*day)
	r := fx.requester("held")
	r.Client = &fosite.DefaultClient{ID: held}
	r.Session = sessionExpiring(fx.account.String(), oauthKindAccess, time.Now().Add(time.Hour))
	if err := fx.store.create(ctx, oauthKindAccess, "access_token-held", r); err != nil {
		t.Fatal(err)
	}
	oldOrphan := fx.newClient(t, 3*day)
	freshOrphan := fx.newClient(t, time.Hour) // may still be registering

	n, err := fx.store.PurgeOrphanOAuthClients(ctx, time.Now().Add(-day), 100)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || fx.clientExists(t, oldOrphan) {
		t.Fatalf("purged = %d, old orphan still there = %v, want it gone", n, fx.clientExists(t, oldOrphan))
	}
	if !fx.clientExists(t, freshOrphan) {
		t.Error("a client younger than the cutoff was purged")
	}
	if !fx.clientExists(t, held) {
		t.Error("a client that holds token rows was purged")
	}
}
