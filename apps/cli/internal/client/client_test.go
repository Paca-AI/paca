package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

func TestSetAuth(t *testing.T) {
	h := http.Header{}
	SetAuth(h, "ory_at_abc")
	assert.Equal(t, "Bearer ory_at_abc", h.Get("Authorization"))
	assert.Empty(t, h.Get("X-API-Key"))

	h = http.Header{}
	SetAuth(h, "paca_key")
	assert.Equal(t, "paca_key", h.Get("X-API-Key"))
	assert.Empty(t, h.Get("Authorization"))
}

func TestARefusedTokenIsRefreshedAndStored(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	var refreshes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			refreshes.Add(1)
			_, _ = io.WriteString(w, `{"access_token":"ory_at_new","refresh_token":"rt2","expires_in":3600}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer ory_at_new" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"success":false,"error":"expired"}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":{"ok":true}}`)
	}))
	defer srv.Close()
	require.NoError(t, config.Update(t.Context(), func(f *config.File) error {
		f.Server(srv.URL).User = &config.Credential{
			Type: config.TypeOAuth, AccessToken: "ory_at_old", RefreshToken: "rt1",
			ExpiresAt: time.Now().Add(time.Hour), TokenURL: srv.URL + "/oauth/token", ClientID: "c",
		}
		return nil
	}))
	c := New(srv.URL, &Stored{Server: srv.URL})

	var out struct{ OK bool }
	require.NoError(t, c.Get(t.Context(), "/thing", nil, &out))

	assert.True(t, out.OK)
	assert.Equal(t, int32(1), refreshes.Load())
	f, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, "rt2", f.Servers[srv.URL].User.RefreshToken)
}

// A download may be sent on to object storage, which must not get the key.
func TestARedirectToAnotherHostCarriesNoCredential(t *testing.T) {
	var leaked atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("X-API-Key") + r.Header.Get("Authorization"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()

	for _, token := range []Key{"paca_key", "ory_at_token"} {
		require.NoError(t, New(srv.URL, token).Get(t.Context(), "/file", nil, nil))
		assert.Empty(t, leaked.Load())
	}
}
