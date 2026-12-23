package settingssvc_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
	settingssvc "github.com/Paca-AI/api/internal/service/settings"
)

func TestSetOAuthRedirectURIAllowlist(t *testing.T) {
	svc := settingssvc.New(newFakeSettingsRepo(&settingsdom.WorkspaceSettings{}))
	ctx := context.Background()

	list := []string{" https://a.example/cb ", "https://b.example/cb", "https://a.example/cb", " "}
	ws, err := svc.SetOAuthRedirectURIAllowlist(ctx, &list, uuid.New())
	if err != nil {
		t.Fatalf("SetOAuthRedirectURIAllowlist: %v", err)
	}
	want := []string{"https://a.example/cb", "https://b.example/cb"}
	if len(ws.OAuthRedirectURIAllowlist) != len(want) {
		t.Fatalf("allowlist = %v, want %v", ws.OAuthRedirectURIAllowlist, want)
	}
	for i := range want {
		if ws.OAuthRedirectURIAllowlist[i] != want[i] {
			t.Fatalf("allowlist = %v, want %v", ws.OAuthRedirectURIAllowlist, want)
		}
	}
}

func TestSetOAuthRedirectURIAllowlist_EmptyStoresEmpty(t *testing.T) {
	svc := settingssvc.New(newFakeSettingsRepo(&settingsdom.WorkspaceSettings{}))
	empty := make([]string, 0)
	ws, err := svc.SetOAuthRedirectURIAllowlist(context.Background(), &empty, uuid.New())
	if err != nil {
		t.Fatalf("SetOAuthRedirectURIAllowlist: %v", err)
	}
	if ws.OAuthRedirectURIAllowlist == nil || len(ws.OAuthRedirectURIAllowlist) != 0 {
		t.Fatalf("allowlist = %v, want an empty non-nil slice", ws.OAuthRedirectURIAllowlist)
	}
}

func TestSetOAuthRedirectURIAllowlist_NilClears(t *testing.T) {
	svc := settingssvc.New(newFakeSettingsRepo(&settingsdom.WorkspaceSettings{
		OAuthRedirectURIAllowlist: []string{"https://a.example/cb"},
	}))
	ws, err := svc.SetOAuthRedirectURIAllowlist(context.Background(), nil, uuid.New())
	if err != nil {
		t.Fatalf("SetOAuthRedirectURIAllowlist: %v", err)
	}
	if ws.OAuthRedirectURIAllowlist != nil {
		t.Fatalf("allowlist = %v, want nil", ws.OAuthRedirectURIAllowlist)
	}
}

func TestSetOAuthRedirectURIAllowlist_RejectsInvalidEntries(t *testing.T) {
	svc := settingssvc.New(newFakeSettingsRepo(&settingsdom.WorkspaceSettings{}))
	for _, bad := range []string{
		"http://app.example/cb",         // not https
		"http://localhost:3000/cb",      // loopback is always allowed, listing it is a mistake
		"https://app.example/cb#frag",   // fragment
		"https://app.example/*",         // wildcard
		"https://user:pass@app.example", // userinfo
		"app.example/cb",                // not absolute
	} {
		list := []string{bad}
		if _, err := svc.SetOAuthRedirectURIAllowlist(context.Background(), &list, uuid.New()); !errors.Is(err, settingsdom.ErrInvalidRedirectURI) {
			t.Errorf("%q: err = %v, want ErrInvalidRedirectURI", bad, err)
		}
	}
}
