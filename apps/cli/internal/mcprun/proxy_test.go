package mcprun

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

func TestProxySwapsItsSecretForTheCredential(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path+"|"+r.Header.Get("X-API-Key")+"|"+r.Header.Get("Authorization"))
	}))
	defer upstream.Close()
	proxy, err := StartProxy(t.Context(), upstream.URL, client.Key("ory_at_real"))
	require.NoError(t, err)
	defer proxy.Close()
	get := func(key string) string {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/api/v1/projects", nil)
		require.NoError(t, err)
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return string(body)
	}

	assert.Equal(t, "/api/v1/projects||Bearer ory_at_real", get(proxy.Secret))
	// Anyone else on this computer gets no credential.
	assert.Equal(t, "/api/v1/projects||", get(""))
	assert.Equal(t, "/api/v1/projects|guess|", get("guess"))
}

func TestTheChildNeverSeesTheCallersCredential(t *testing.T) {
	t.Setenv("PACA_API_KEY", "the-users-key")
	t.Setenv("PACA_AGENT_ID", "leftover")

	env := environment(&Proxy{URL: "http://127.0.0.1:1", Secret: "s3cret"}, Options{
		Server: "https://paca.example.com", Env: map[string]string{"PACA_PROJECT_ID": "p", "PACA_AGENT_ID": ""},
	})

	joined := "\n" + strings.Join(env, "\n") + "\n"
	assert.NotContains(t, joined, "the-users-key")
	assert.NotContains(t, joined, "leftover")
	assert.Contains(t, joined, "\nPACA_API_KEY=s3cret\n")
	assert.Contains(t, joined, "\nPACA_API_URL=http://127.0.0.1:1\n")
	assert.Contains(t, joined, "\nPACA_SERVER_URL=https://paca.example.com\n")
	assert.Contains(t, joined, "\nPACA_PROJECT_ID=p\n")
}

func TestCommandUsesTheCLIsOwnRelease(t *testing.T) {
	none := func(string) string { return "" }
	argv, err := Command(func(string) string { return "node /x/mcp.js" }, "1.2.3")
	require.NoError(t, err)
	assert.Equal(t, []string{"node", "/x/mcp.js"}, argv)

	if argv, err = Command(none, "1.2.3"); err == nil {
		assert.Equal(t, "@paca-ai/paca-mcp@1.2.3", argv[len(argv)-1])
	}
	if argv, err = Command(none, "dev"); err == nil {
		assert.Equal(t, "@paca-ai/paca-mcp@latest", argv[len(argv)-1])
	}
}
