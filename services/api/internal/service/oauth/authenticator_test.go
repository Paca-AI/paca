package oauthsvc

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	userdom "github.com/Paca-AI/api/internal/domain/user"
)

// fakeUsers resolves ids it was told about, like the users table: anything
// else (deleted or never existed) is userdom.ErrNotFound.
type fakeUsers map[uuid.UUID]bool

func (f fakeUsers) FindByID(_ context.Context, id uuid.UUID) (*userdom.User, error) {
	if !f[id] {
		return nil, userdom.ErrNotFound
	}
	return &userdom.User{ID: id}, nil
}

// issue runs the code flow and returns the access token, refresh token and
// the user the grant belongs to (registered in users).
func issue(t *testing.T, p fosite.OAuth2Provider, users fakeUsers, mutate func(url.Values)) (at, rt, code string, sub uuid.UUID) {
	t.Helper()
	code, sess, err := authorize(t, p, authorizeQuery(mutate))
	if err != nil {
		t.Fatal(err)
	}
	sub = uuid.MustParse(sess.Subject)
	users[sub] = true
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	rts, _ := resp.GetExtra("refresh_token").(string)
	return resp.GetAccessToken(), rts, code, sub
}

func TestAuthenticator_AcceptsAValidAccessTokenForItsUser(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	users := fakeUsers{}
	at, _, _, sub := issue(t, p, users, nil)

	got, kind, _, err := NewAuthenticator(p, users, testPublicURL).AuthenticateAccessToken(t.Context(), at)
	if err != nil || got != sub || kind != accountdom.KindUser {
		t.Fatalf("got (%v, %v, %v), want user %v", got, kind, err, sub)
	}
}

func TestAuthenticator_RefusesEverythingElse(t *testing.T) {
	ctx := t.Context()
	tests := []struct {
		name  string
		token func(t *testing.T) (string, *Authenticator)
	}{
		{"wrong audience: token issued for another resource", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, nil)
			return at, NewAuthenticator(p, users, "https://other.example.com")
		}},
		{"no mcp scope", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, func(q url.Values) { q.Set("scope", "offline_access") })
			return at, NewAuthenticator(p, users, testPublicURL)
		}},
		{"expired", func(t *testing.T) (string, *Authenticator) {
			cfg := testConfig()
			cfg.AccessTokenTTL = -time.Hour
			p, _ := newTestProvider(t, cfg)
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, nil)
			return at, NewAuthenticator(p, users, testPublicURL)
		}},
		{"revoked", func(t *testing.T) (string, *Authenticator) {
			p, store := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, nil)
			clear(store.AccessTokens)
			return at, NewAuthenticator(p, users, testPublicURL)
		}},
		{"user deleted after the grant", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, sub := issue(t, p, users, nil)
			delete(users, sub)
			return at, NewAuthenticator(p, users, testPublicURL)
		}},
		{"subject is not a uuid", func(t *testing.T) (string, *Authenticator) {
			p, store := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, nil)
			for _, r := range store.AccessTokens {
				r.GetSession().(*fosite.DefaultSession).Subject = "not-a-uuid"
			}
			return at, NewAuthenticator(p, users, testPublicURL)
		}},
		{"tampered signature", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			at, _, _, _ := issue(t, p, users, nil)
			return at[:len(at)-2] + "xx", NewAuthenticator(p, users, testPublicURL)
		}},
		{"a refresh token is not an access token", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			_, rt, _, _ := issue(t, p, users, nil)
			return rt, NewAuthenticator(p, users, testPublicURL)
		}},
		{"an authorization code is not an access token", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			users := fakeUsers{}
			code, sess, err := authorize(t, p, authorizeQuery(nil))
			if err != nil {
				t.Fatal(err)
			}
			users[uuid.MustParse(sess.Subject)] = true
			return code, NewAuthenticator(p, users, testPublicURL)
		}},
		{"empty", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			return "", NewAuthenticator(p, fakeUsers{}, testPublicURL)
		}},
		{"a JWT", func(t *testing.T) (string, *Authenticator) {
			p, _ := newTestProvider(t, testConfig())
			return "eyJhbGciOiJIUzI1NiJ9.e30.x", NewAuthenticator(p, fakeUsers{}, testPublicURL)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok, a := tc.token(t)
			if id, _, _, err := a.AuthenticateAccessToken(ctx, tok); err == nil {
				t.Fatalf("accepted, as %v", id)
			}
		})
	}
}

func TestAuthenticator_ErrorNeverEchoesTheToken(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	users := fakeUsers{}
	at, _, _, _ := issue(t, p, users, nil)
	_, _, _, err := NewAuthenticator(p, users, "https://other.example.com").AuthenticateAccessToken(t.Context(), at)
	if err == nil || strings.Contains(err.Error(), at) {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatalf("err = %v, want ErrInvalidAccessToken", err)
	}
}

// fakeToucher records the request ids it was asked to touch.
type fakeToucher struct {
	ids []string
	err error
}

func (f *fakeToucher) TouchAccessToken(_ context.Context, requestID string) error {
	f.ids = append(f.ids, requestID)
	return f.err
}

func TestAuthenticator_RecordsUseOfAnAcceptedToken(t *testing.T) {
	p, store := newTestProvider(t, testConfig())
	users := fakeUsers{}
	at, _, _, sub := issue(t, p, users, nil)
	touch := &fakeToucher{}
	a := NewAuthenticator(p, users, testPublicURL).WithUseTracker(touch)

	if got, _, _, err := a.AuthenticateAccessToken(t.Context(), at); err != nil || got != sub {
		t.Fatalf("got (%v, %v), want %v", got, err, sub)
	}
	var want string
	for _, r := range store.AccessTokens {
		want = r.GetID()
	}
	if len(touch.ids) != 1 || touch.ids[0] != want {
		t.Fatalf("touched %v, want [%s]", touch.ids, want)
	}
}

func TestAuthenticator_UseTrackingFailureDoesNotFailAuth(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	users := fakeUsers{}
	at, _, _, sub := issue(t, p, users, nil)
	a := NewAuthenticator(p, users, testPublicURL).WithUseTracker(&fakeToucher{err: errors.New("db down")})

	if got, _, _, err := a.AuthenticateAccessToken(t.Context(), at); err != nil || got != sub {
		t.Fatalf("got (%v, %v), want %v", got, err, sub)
	}
}

func TestAuthenticator_DoesNotRecordRefusedTokens(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	users := fakeUsers{}
	at, _, _, sub := issue(t, p, users, nil)
	delete(users, sub)
	touch := &fakeToucher{}

	_, _, _, err := NewAuthenticator(p, users, testPublicURL).WithUseTracker(touch).AuthenticateAccessToken(t.Context(), at)
	if err == nil || len(touch.ids) != 0 {
		t.Fatalf("err = %v, touched %v", err, touch.ids)
	}
}
