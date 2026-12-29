package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routeList is written by the API's own tests (TestRouteList), so a route added
// there fails here until it has a command or a reason to have none.
const routeList = "../../../../services/api/internal/transport/http/router/testdata/routes.txt"

// handWritten are the routes of the commands that are not in the ops table.
var handWritten = []string{
	"GET /users/me", "GET /agents/me", // auth status
	"POST /agents/me/bridge-ticket",                             // agent bridge
	"GET /projects/{}/docs/{}", "GET /projects/{}/docs/by-path", // doc read
	"PUT /projects/{}/docs/by-path",           // doc write
	"POST /projects/{}/config-bundles/export", // bundle
	"POST /projects/{}/config-bundles/preview",
	"POST /projects/{}/config-bundles/apply",
}

// noCommand says why a route has no command of its own. A key ending in "*"
// covers every route that starts with it, whatever the method.
var noCommand = map[string]string{
	// Signing in from a browser.
	"* /auth/*":                              "browser sign-in; the CLI uses OAuth or an API key (paca auth)",
	"* /oauth/*":                             "browser consent of an OAuth sign-in",
	"* /users/me/mfa*":                       "account security is web-only (paca account open security)",
	"* /users/me/passkeys*":                  "account security is web-only",
	"* /users/me/sessions*":                  "account security is web-only",
	"* /users/me/api-keys*":                  "account security is web-only (paca account open api-keys)",
	"* /users/me/oauth-connectors*":          "account security is web-only",
	"PATCH /users/me/password":               "account security is web-only",
	"* /admin/agents/{}/oauth-consent":       "the browser page that approves paca agent login",
	"* /projects/{}/agents/{}/oauth-consent": "the browser page that approves paca agent login",
	// Secrets of agents and service accounts are minted in a signed-in browser.
	"* /admin/service-accounts/{}/api-keys*":    "API keys are web-only",
	"* /admin/agents/{}/acp-bridge-token":       "agent keys are web-only; use paca agent login",
	"* /admin/agents/{}/mcp-agent-key":          "agent keys are web-only; use paca agent login",
	"* /projects/{}/agents/{}/acp-bridge-token": "agent keys are web-only; use paca agent login",
	"* /projects/{}/agents/{}/mcp-agent-key":    "agent keys are web-only; use paca agent login",
	// An import takes a Jira API token and a choice of who each person is.
	"* /imports/jira*":         "imports are set up in the web app's wizard",
	"* /projects/{}/imports/*": "imports are watched and retried on their page in the web app",
	// An agent could use the sign-in of the computer it runs on to answer itself.
	"POST /agents/conversations/{}/permission-requests/{}/answer":      "answering an agent's permission request is web-only",
	"POST /projects/{}/conversations/{}/permission-requests/{}/answer": "answering an agent's permission request is web-only",
	// Not for people or agents at a command line.
	"PUT /projects/{}/opened":       "the web app notes what you opened, to order its home page",
	"* /.well-known/*":              "OAuth discovery, read by paca auth login",
	"* /plugins/{}/*":               "a plugin's own endpoints: paca api",
	"* /plugin-assets/*":            "a plugin's web files",
	"POST /git/webhooks/{}":         "called by the Git provider",
	"POST /webhooks/automations/{}": "called by other systems to start an automation",
	"* /users/me/push/*":            "browser push subscriptions",
	"POST /projects/{}/environments/{}/port-forwards/{}/annotations/upload-url":         "the browser extension uploads screenshots",
	"POST /projects/{}/environments/{}/port-forwards/{}/annotations/{}/complete-upload": "the browser extension uploads screenshots",
	"POST /projects/{}/environments/{}/terminal-ticket":                                 "the web terminal; at a command line use SSH",
	"POST /projects/{}/environments/{}/stats-ticket":                                    "live graphs of the web app",
	// Agent hooks are configured in the web app in this slice.
	"* /admin/agents/{}/hooks*":       "agent hooks are configured in the web app",
	"* /projects/{}/agents/{}/hooks*": "agent hooks are configured in the web app",
}

var anyParam = regexp.MustCompile(`\{[^}]*\}`)

// canonical drops what differs between how a route is declared and called.
func canonical(route string) string {
	method, path, _ := strings.Cut(route, " ")
	path = strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1"), "/")
	return method + " " + anyParam.ReplaceAllString(path, "{}")
}

func excluded(route string) bool {
	method, path, _ := strings.Cut(route, " ")
	for key := range noCommand {
		m, p, _ := strings.Cut(key, " ")
		if m != "*" && m != method {
			continue
		}
		if prefix, ok := strings.CutSuffix(p, "*"); ok {
			if strings.HasPrefix(path, strings.TrimSuffix(prefix, "/")) {
				return true
			}
		} else if p == path {
			return true
		}
	}
	return false
}

func TestEveryRouteHasACommand(t *testing.T) {
	raw, err := os.ReadFile(routeList)
	require.NoError(t, err)

	covered := map[string]bool{}
	for _, o := range ops {
		covered[canonical(o.route)] = true
	}
	for _, r := range handWritten {
		covered[canonical(r)] = true
	}
	for _, u := range uploads {
		initiate, complete := u.steps()
		covered[canonical("POST "+initiate)] = true
		covered[canonical("POST "+complete)] = true
	}

	routes := map[string]bool{}
	var missing []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		route := canonical(line)
		routes[route] = true
		if !covered[route] && !excluded(route) {
			missing = append(missing, route)
		}
	}
	assert.Empty(t, missing, "routes with no command; add one to ops or say why in noCommand")

	for route := range covered {
		assert.True(t, routes[route], "a command calls %q, which the API does not have", route)
	}
}
