package router

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// accountParams are the URL parameters that hold an account id.
var accountParams = []string{"{userId}", "{agentId}", "{serviceAccountId}"}

// controlExempt lists the writing routes under one account that deliberately do
// not need control of it, keyed by method and the path after the account id.
// The same entry applies to every kind of account.
var controlExempt = map[string]string{
	"DELETE ":                                  "deleting an account takes authority away",
	"PATCH ":                                   "only for service accounts: name and description",
	"PUT /roles":                               "has its own gate: roles:assign per role",
	"DELETE /api-keys/{keyId}":                 "takes authority away",
	"PUT /allowed-cidrs":                       "settings.security:write is root by itself",
	"DELETE /mfa":                              "settings.security:write is root by itself",
	"POST /avatar/initiate-upload":             "picture only",
	"POST /avatar/complete-upload":             "picture only",
	"DELETE /avatar":                           "picture only",
	"POST /verify-cli-login":                   "probes the login, changes nothing the agent runs",
	"POST /git/identity/setup":                 "the agent's account on the Git platform; needs git.identities:manage",
	"DELETE /git/identity":                     "takes authority away",
	"POST /git/identity/access/begin":          "installs that identity on an account; needs git:write",
	"POST /chat-sessions":                      "using the agent, not configuring it",
	"POST /chat-sessions/{sessionId}/messages": "using the agent, not configuring it",
}

// TestEveryAccountChangeNeedsControl walks the router: a route that writes to
// one account must require control of it, or be listed with the reason.
func TestEveryAccountChangeNeedsControl(t *testing.T) {
	deps := coverageDeps(iam.NewAuthorizer(nil, iam.NewRegistry(), iam.NewAttributeSchema()))
	deps.MFA = handler.NewMFAHandler(nil, nil)
	controlled := 0
	for _, rt := range walkGates(t, deps) {
		for _, param := range accountParams {
			_, sub, ok := strings.Cut(rt.pattern, "/"+param)
			if !ok || rt.method == http.MethodGet {
				continue
			}
			if slices.ContainsFunc(rt.gates, func(g gateHandler) bool { return g.resource == resControl }) {
				controlled++
				continue
			}
			if _, ok := controlExempt[rt.method+" "+sub]; !ok {
				t.Errorf("%s %s changes an account without require.Control", rt.method, rt.pattern)
			}
		}
	}
	if controlled == 0 {
		t.Error("no route has the control gate")
	}
}

// A new user or global agent starts with the default role, and its creator
// chooses what controls it.
func TestCreatingAnAccountNeedsTheDefaultRole(t *testing.T) {
	deps := coverageDeps(iam.NewAuthorizer(nil, iam.NewRegistry(), iam.NewAttributeSchema()))
	want := map[string]bool{"POST /api/v1/admin/users": true, "POST /api/v1/admin/agents": true}
	for _, rt := range walkGates(t, deps) {
		if !want[rt.key()] {
			continue
		}
		delete(want, rt.key())
		if !slices.ContainsFunc(rt.gates, func(g gateHandler) bool { return g.resource == resDefaultRole }) {
			t.Errorf("%s lacks require.GrantDefaultRole()", rt.key())
		}
	}
	for key := range want {
		t.Errorf("%s is not registered", key)
	}
}
