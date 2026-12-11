package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

func TestOAuthClientRepository_CreateStoresMetadataAndHashOnly(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewOAuthClientRepository(db)
	c := &oauthdom.Client{
		ID:                      uuid.NewString(),
		SecretHash:              []byte("$2a$10$hash"),
		Name:                    "Claude",
		RedirectURIs:            []string{"https://claude.ai/api/mcp/auth_callback", "http://localhost/cb"},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		Scopes:                  []string{"mcp", "offline_access"},
		TokenEndpointAuthMethod: "client_secret_basic",
		CreatedAt:               time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := repo.Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}

	var row struct {
		SecretHash   []byte    `db:"secret_hash"`
		Name         string    `db:"name"`
		RedirectURIs string    `db:"redirect_uris"`
		Scopes       string    `db:"scopes"`
		AuthMethod   string    `db:"token_endpoint_auth_method"`
		CreatedAt    time.Time `db:"created_at"`
	}
	if err := db.GetContext(t.Context(), &row, `SELECT secret_hash, name, array_to_string(redirect_uris, ' ') AS redirect_uris, array_to_string(scopes, ' ') AS scopes, token_endpoint_auth_method, created_at FROM oauth_clients WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if string(row.SecretHash) != "$2a$10$hash" || row.Name != "Claude" || row.RedirectURIs != "https://claude.ai/api/mcp/auth_callback http://localhost/cb" ||
		row.Scopes != "mcp offline_access" || row.AuthMethod != "client_secret_basic" ||
		!row.CreatedAt.Equal(c.CreatedAt) {
		t.Errorf("row = %+v", row)
	}

	// A public client stores no secret hash at all.
	pub := *c
	pub.ID, pub.SecretHash, pub.TokenEndpointAuthMethod = uuid.NewString(), nil, "none"
	if err := repo.Create(t.Context(), &pub); err != nil {
		t.Fatal(err)
	}
	var isNull bool
	if err := db.GetContext(t.Context(), &isNull, `SELECT secret_hash IS NULL FROM oauth_clients WHERE id = $1`, pub.ID); err != nil || !isNull {
		t.Errorf("public client secret_hash IS NULL = %v (%v)", isNull, err)
	}
}

func TestOAuthClientRepository_GetReturnsTheDisplayFieldsOrNotFound(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewOAuthClientRepository(db)
	c := &oauthdom.Client{
		ID: uuid.NewString(), Name: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"},
		GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"}, Scopes: []string{"mcp"},
		TokenEndpointAuthMethod: "none", CreatedAt: time.Now().UTC(),
	}
	if err := repo.Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(t.Context(), c.ID)
	if err != nil || got.ID != c.ID || got.Name != "Claude" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := repo.Get(t.Context(), uuid.NewString()); !errors.Is(err, oauthdom.ErrClientNotFound) {
		t.Errorf("unknown id: err = %v, want ErrClientNotFound", err)
	}
	if _, err := repo.Get(t.Context(), "not-a-uuid"); !errors.Is(err, oauthdom.ErrClientNotFound) {
		t.Errorf("non-uuid id: err = %v, want ErrClientNotFound", err)
	}
}
