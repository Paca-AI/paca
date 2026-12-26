package cli

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

const testTimeout = 20 * time.Second

func store(t *testing.T, server string, change func(*config.Server)) {
	t.Helper()
	require.NoError(t, config.Update(t.Context(), func(f *config.File) error {
		change(f.Server(server))
		f.Current = server
		return nil
	}))
}

func grant(token string) *config.Credential {
	return &config.Credential{Type: config.TypeOAuth, AccessToken: token, RefreshToken: "rt", ExpiresAt: time.Now().Add(time.Hour)}
}

func TestAgentLoginThenBridgeTicket(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	paca := newFakePaca(t)
	paca.data("GET /api/v1/agents/me", map[string]any{"id": agentUUID, "name": "Builder", "handle": "builder"})
	paca.data("POST /api/v1/agents/me/bridge-ticket", map[string]any{"ticket": "tick-1", "expires_in": 60})

	code, _, stderr := run(t, nil, "agent", "login", agentUUID, "--project", projectUUID, "--server", paca.URL, "--no-browser")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, stderr, "signed in as agent Builder (@builder)")
	assert.Contains(t, stderr, "paca agent bridge "+agentUUID)

	// The sign-in was asked for this agent, as an agent.
	authorize := authorizeURL.FindString(stderr)
	assert.Contains(t, authorize, "agent_id="+agentUUID)
	assert.Contains(t, authorize, "project_id="+projectUUID)
	assert.Contains(t, authorize, "scope=agent+offline_access")
	assert.Contains(t, authorize, "code_challenge_method=S256")

	cfg, err := config.Load()
	require.NoError(t, err)
	require.NotNil(t, cfg.Servers[paca.URL])
	assert.Nil(t, cfg.Servers[paca.URL].User, "an agent sign-in must not sign the user in")
	require.NotNil(t, cfg.Servers[paca.URL].Agents[agentUUID])

	signed := signIns{&App{Getenv: func(string) string { return "" }}}
	assert.Equal(t, paca.URL, signed.Server())
	assert.Equal(t, []string{agentUUID}, signed.Agents(paca.URL))

	fields, err := signed.Credential(paca.URL, agentUUID)(t.Context())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"ticket": "tick-1"}, fields)
	tickets := paca.calls("POST /api/v1/agents/me/bridge-ticket")
	require.Len(t, tickets, 1)
	assert.Equal(t, "Bearer ory_at_first", tickets[0].Authorization)
}

func TestAgentLoginRefusesAnotherAgent(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	paca := newFakePaca(t)
	paca.data("GET /api/v1/agents/me", map[string]any{"id": projectUUID, "name": "Other", "handle": "other"})

	code, _, stderr := run(t, nil, "agent", "login", agentUUID, "--server", paca.URL, "--no-browser")

	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, "different agent")
	assert.Len(t, paca.calls("POST /oauth/revoke"), 1, "the unwanted grant is ended")
	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Nil(t, cfg.Servers[paca.URL])
}

func TestBridgeStopsWhenTheSignInHasEnded(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	paca := newFakePaca(t)
	store(t, paca.URL, func(s *config.Server) {
		old := grant("ory_at_old")
		old.TokenURL = paca.URL + "/oauth/token"
		s.Agents = map[string]*config.Credential{agentUUID: old}
	})
	paca.on("POST /api/v1/agents/me/bridge-ticket", plainJSON(http.StatusUnauthorized, map[string]any{"success": false, "error": "token is not valid"}))
	paca.on("POST /oauth/token", plainJSON(http.StatusBadRequest, map[string]any{"error": "invalid_grant"}))
	signed := signIns{&App{Getenv: func(string) string { return "" }}}

	_, err := signed.Credential(paca.URL, agentUUID)(t.Context())

	require.Error(t, err)
	assert.True(t, signInEnded(err))
	assert.Contains(t, err.Error(), "paca agent login "+agentUUID)
}

// paca agent login takes a handle, so the bridge does too.
func TestBridgeTakesTheHandleOfASignedInAgent(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	paca := newFakePaca(t)
	store(t, paca.URL, func(s *config.Server) {
		s.Agents = map[string]*config.Credential{agentUUID: grant("ory_at_agent")}
	})
	paca.data("GET /api/v1/agents/me", map[string]any{"id": agentUUID, "name": "Builder", "handle": "builder"})
	// Ends the run once the bridge has asked for a ticket.
	paca.on("POST /api/v1/agents/me/bridge-ticket", plainJSON(http.StatusForbidden, map[string]any{"success": false, "error": "no"}))

	_, _, stderr := run(t, nil, "agent", "bridge", "@Builder", "--workspace", t.TempDir())

	assert.NotContains(t, stderr, "is not signed in")
	assert.Len(t, paca.calls("POST /api/v1/agents/me/bridge-ticket"), 1)

	_, _, stderr = run(t, nil, "agent", "bridge", "reviewer", "--workspace", t.TempDir())
	assert.Contains(t, stderr, "agent reviewer is not signed in")
}

// An agent run from a shell that has the person's API key must stay the agent,
// and an agent that is not signed in must never become the person.
func TestCredentialOfAnAgent(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	const server = "https://paca.example.com"
	store(t, server, func(s *config.Server) {
		s.User = grant("ory_at_user")
		s.Agents = map[string]*config.Credential{agentUUID: grant("ory_at_agent")}
	})
	token := func(env map[string]string) (string, error) {
		app := &App{Getenv: func(k string) string { return env[k] }}
		return app.source(server).Token(context.Background())
	}

	got, err := token(map[string]string{"PACA_AGENT_ID": agentUUID, "PACA_API_KEY": "the-users-key"})
	require.NoError(t, err)
	assert.Equal(t, "ory_at_agent", got)

	got, err = token(nil)
	require.NoError(t, err)
	assert.Equal(t, "ory_at_user", got)

	got, err = token(map[string]string{"PACA_API_KEY": "a-key"})
	require.NoError(t, err)
	assert.Equal(t, "a-key", got)

	// The key an agent was given is its own way in.
	got, err = token(map[string]string{"PACA_AGENT_ID": projectUUID, "PACA_API_KEY": "the-agents-key"})
	require.NoError(t, err)
	assert.Equal(t, "the-agents-key", got)

	_, err = token(map[string]string{"PACA_AGENT_ID": projectUUID})
	require.ErrorIs(t, err, client.ErrNotSignedIn)
}

func TestSessionGetsThePacaTools(t *testing.T) {
	env := map[string]string{"PACA_CONFIG_DIR": "/cfg"}
	signed := signIns{&App{Getenv: func(k string) string { return env[k] }}}

	servers := signed.MCPServers("https://paca.example.com", agentUUID)(projectUUID, "conv-1")

	require.Len(t, servers, 1)
	assert.Equal(t, "paca", servers[0].Name)
	assert.Equal(t, []string{"--server", "https://paca.example.com", "--agent", agentUUID, "mcp"}, servers[0].Args)
	got := map[string]string{}
	for _, v := range servers[0].Env {
		got[v.Name] = v.Value
	}
	assert.Equal(t, map[string]string{
		"PACA_AGENT_ID": agentUUID, "PACA_CONFIG_DIR": "/cfg",
		"PACA_PROJECT_ID": projectUUID, "PACA_CONVERSATION_ID": "conv-1",
	}, got, "no key or token is handed to the coding CLI")
}

func TestLegacyBridgeArgs(t *testing.T) {
	assert.Equal(t, []string{"--version"}, LegacyBridgeArgs([]string{"version"}))
	assert.Equal(t, []string{"agent", "bridge", "run", "--token", "t"}, LegacyBridgeArgs([]string{"run", "--token", "t"}))
}
