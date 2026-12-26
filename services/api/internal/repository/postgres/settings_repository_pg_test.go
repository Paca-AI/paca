package postgres

import (
	"context"
	"slices"
	"testing"

	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
)

func TestSettings_OAuthRedirectURIAllowlistRoundTrip(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewSettingsRepository(f.db)

	ws, err := repo.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ws.OAuthRedirectURIAllowlist != nil {
		t.Fatalf("default allowlist = %v, want nil", ws.OAuthRedirectURIAllowlist)
	}

	want := []string{"https://a.example/cb", "https://oauth-redirect.googleusercontent.com/r/client-id"}
	if _, err := repo.WithLock(ctx, func(ws *settingsdom.WorkspaceSettings) (*settingsdom.WorkspaceSettings, error) {
		ws.OAuthRedirectURIAllowlist = want
		return ws, nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := repo.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.OAuthRedirectURIAllowlist, want) {
		t.Fatalf("allowlist = %v, want %v", got.OAuthRedirectURIAllowlist, want)
	}

	// An explicit empty list must stay non-nil (meaning "loopback only")
	// after the JSONB round trip; nil would mean "use the env default".
	if _, err := repo.WithLock(ctx, func(ws *settingsdom.WorkspaceSettings) (*settingsdom.WorkspaceSettings, error) {
		ws.OAuthRedirectURIAllowlist = []string{}
		return ws, nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.OAuthRedirectURIAllowlist == nil || len(got.OAuthRedirectURIAllowlist) != 0 {
		t.Fatalf("empty allowlist = %v, want an empty non-nil slice", got.OAuthRedirectURIAllowlist)
	}
}
