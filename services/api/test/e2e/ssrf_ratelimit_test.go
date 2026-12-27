package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestSSOPrivateIssuerNeedsOperatorOptIn: an administrator cannot point the
// API at an address inside the deployment unless the operator listed the host
// in SSO_PRIVATE_HOSTS.
func TestSSOPrivateIssuerNeedsOperatorOptIn(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t, func(o *e2eOptions) { o.ssoPrivateHosts = nil })
	idp := newE2EIDP(t) // listens on 127.0.0.1

	const password = "supersecret"
	seedUser(t, env, "root", password, "Root")
	assignPlatformRole(t, env, "root", "SUPER_ADMIN")
	root := newLoggedInClient(t, env, "root", password)

	for _, issuer := range []string{
		idp.srv.URL,
		strings.Replace(idp.srv.URL, "127.0.0.1", "localhost", 1),
		"http://10.0.0.1",
		"http://100.64.0.1",
		"http://[fd00::1]",
		"http://169.254.169.254",
	} {
		status, out := doJSON(t, env, root, http.MethodPost, "/api/v1/admin/sso/providers", map[string]any{
			"slug": "corp", "display_name": "Corp SSO", "issuer_url": issuer,
			"client_id": "paca-e2e", "enabled": true,
		})
		if status != http.StatusBadRequest || out.ErrorCode != "SSO_DISCOVERY_FAILED" ||
			!strings.Contains(out.Error, "SSO_PRIVATE_HOSTS") {
			t.Errorf("issuer %s: got %d %s: %s", issuer, status, out.ErrorCode, out.Error)
		}
	}
}

// TestAutomationWebhookRateLimit: the unauthenticated webhook receiver is
// limited per client address, with room for a legitimate burst.
func TestAutomationWebhookRateLimit(t *testing.T) {
	t.Parallel()
	const authRateLimit = 5
	const budget = 60 * authRateLimit
	env := newE2EEnv(t, func(o *e2eOptions) { o.authRateLimit = authRateLimit })

	ownerUsername := "webhook-limit-owner-" + uuid.NewString()
	seedTaskMemberUser(t, env, ownerUsername, "webhooklimitowner1")
	client, token := taskMemberLogin(t, env, ownerUsername, "webhooklimitowner1")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	task := createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{"title": "Webhook target"})
	automationID := createAutomationViaAPI(t, env, client, token, projID, "Rate limited")
	trigger := addAutomationNodeViaAPI(t, env, client, token, projID, automationID,
		"trigger", "api_trigger", map[string]any{"target_task_id": task["id"]})
	action := addAutomationNodeViaAPI(t, env, client, token, projID, automationID,
		"action", "update_task", map[string]any{"update": map[string]any{"title": "Triggered"}})
	triggerID, _ := trigger["id"].(string)
	actionID, _ := action["id"].(string)
	addAutomationEdgeViaAPI(t, env, client, token, projID, automationID, triggerID, actionID)
	webhookToken := generateWebhookTokenViaAPI(t, env, client, token, projID, automationID, triggerID)
	activateAutomationViaAPI(t, env, client, token, projID, automationID)

	// post returns the status and Retry-After of one delivery.
	post := func(ip, secret string) (int, string) {
		req := mustRequest(env.ctx, t, http.MethodPost,
			fmt.Sprintf("%s/api/v1/webhooks/automations/%s", env.base, triggerID), nil)
		req.Header.Set("X-Forwarded-For", ip)
		req.Header.Set("X-Webhook-Token", secret)
		resp := mustDo(t, http.DefaultClient, req)
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode, resp.Header.Get("Retry-After")
	}

	// A burst of genuine deliveries from one address all gets through.
	for i := range 100 {
		if status, _ := post("198.51.100.7", webhookToken); status != http.StatusAccepted {
			t.Fatalf("delivery %d of a burst: got %d", i+1, status)
		}
	}
	// A flood of guesses is cut off once it passes the budget.
	for i := range budget {
		if status, _ := post("203.0.113.9", "guess"); status != http.StatusUnauthorized {
			t.Fatalf("guess %d: got %d", i+1, status)
		}
	}
	if status, retry := post("203.0.113.9", "guess"); status != http.StatusTooManyRequests || retry == "" {
		t.Fatalf("over budget: got %d, Retry-After %q", status, retry)
	}
	// Other senders keep their own budget.
	if status, _ := post("198.51.100.8", webhookToken); status != http.StatusAccepted {
		t.Fatalf("another address: got %d", status)
	}
}
