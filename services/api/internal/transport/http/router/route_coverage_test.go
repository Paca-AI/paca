package router

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/config"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// Route coverage (spec 6.2): every registered route that is not reviewed as
// open must declare an authorization gate.
//
// How gates are detected: every guards gate is wrapped by markGate, which
// makes the handler it builds a gateHandler (no runtime effect). chi.Walk
// hands us each route's full middleware list (group r.Use and inline r.With);
// applying each middleware to a stub and type-asserting the result finds the
// gates without running any request, and gateHandler.resource tells which
// resource the gate authorizes against.
//
// The open (ungated) allow-list is openRouteGroups in authorization_test.go —
// one reviewed list, each group with its reason, shared with the behavioural
// TestEveryRouteIsGuarded so the two cannot drift: public infrastructure
// (health, version/releases, branding, environments/config, plugin and skill
// listings), credential exchange (/auth/* login/refresh/password-set/logout,
// automation webhooks), the plugin proxy (gated per-manifest inside the
// handler), self-service /users/me/*, handler-scoped listings (/projects,
// workspace-stats and workspace-trend, search, port-forward resolve, members/me/permissions and its batch check) and the
// list of global agents to pick from.

// routeGates is one walked route and the gates declared on it.
type routeGates struct {
	method, pattern string
	gates           []gateHandler
	handler         http.Handler // the route's real middleware chain over a 204 stub
}

func (r routeGates) key() string { return r.method + " " + r.pattern }

func coverageDeps(iamAuth *iam.Authorizer) Deps {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return Deps{
		TokenManager:        jwttoken.New("test-secret", 15*time.Minute, 24*time.Hour),
		IAM:                 iamAuth,
		AgentEnvironments:   noEnvironment{},
		AgentScopes:         noEnvironment{},
		Conversations:       noConversations{},
		ChatSessions:        noChatSessions{},
		FileAreas:           noFileAreas{},
		FileTasks:           noFileAreas{},
		DocTrees:            noDocTrees{},
		TaskNumbers:         noTaskNumbers{},
		SessionEnvironments: noEnvironment{},
		Health:              handler.NewHealthHandler(),
		Version:             handler.NewVersionHandler(config.ReleaseConfig{}, nil, log),
		Auth:                handler.NewAuthHandler(nil, handler.CookieConfig{}),
		User:                handler.NewUserHandler(nil),
		Role:                handler.NewRoleHandler(nil),
		Roles:               fixedRoles{},
		Project:             handler.NewProjectHandler(nil, iamAuth),
		Task:                handler.NewTaskHandler(nil, nil, nil),
		Initiative:          handler.NewInitiativeHandler(nil),
		ProjectGroup:        handler.NewProjectGroupHandler(nil, iamAuth),
		GroupRoles:          fixedRoles{},
		Sprint:              handler.NewSprintHandler(nil, nil),
		View:                handler.NewViewHandler(nil),
		Attachment:          handler.NewAttachmentHandler(nil, nil),
		Document:            handler.NewDocumentHandler(nil, nil),
		DocFile:             handler.NewDocFileHandler(nil),
		File:                handler.NewFileHandler(nil, nil, nil),
		Notification:        handler.NewNotificationHandler(nil),
		Push:                handler.NewPushHandler(nil),
		NotificationHealth:  handler.NewNotificationHealthHandler(nil),
		APIKey:              handler.NewAPIKeyHandler(nil),
		ServiceAccount:      handler.NewServiceAccountHandler(nil, nil),
		Plugin:              handler.NewPluginHandler(nil, nil, nil),
		Skills:              handler.NewSkillsHandler(nil, nil),
		PluginAssets:        handler.NewPluginAssetsHandler(nil),
		Agent:               handler.NewAgentHandler(nil, "", "", ""),
		ConfigBundle:        handler.NewConfigBundleHandler(nil),
		Environment:         handler.NewEnvironmentHandler(nil, ""),
		Git:                 handler.NewGitHandler(nil),
		ProjectExport:       handler.NewProjectExportHandler(nil),
		ProjectImport:       handler.NewProjectImportHandler(nil),
		Annotation:          handler.NewAnnotationHandler(nil),
		Conversation:        handler.NewConversationHandler(nil),
		Automation:          handler.NewAutomationHandler(nil),
		Settings:            handler.NewSettingsHandler(nil),
		SSO:                 handler.NewSSOHandler(nil, nil, ""),
		MFA:                 handler.NewMFAHandler(nil, nil),
		OAuthMetadata:       handler.NewOAuthMetadataHandler("https://paca.example.com"),
		OAuthRegister:       handler.NewOAuthRegisterHandler(nil, func(context.Context) []string { return nil }),
		OAuthAuthorize:      handler.NewOAuthAuthorizeHandler(nil, "https://paca.example.com"),
		OAuthConsent:        handler.NewOAuthConsentHandler(nil, nil, "https://paca.example.com"),
		OAuthRevoke:         handler.NewOAuthRevokeHandler(nil),
		OAuthConnectors:     handler.NewOAuthConnectorHandler(nil),
		Log:                 log,
	}
}

// walkGates builds the full router from deps and returns every route with its
// declared gates.
func walkGates(t *testing.T, deps Deps) []routeGates {
	t.Helper()
	routes, ok := New(deps).(chi.Routes)
	if !ok {
		t.Fatal("router is not chi.Routes")
	}
	stub := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	var out []routeGates
	err := chi.Walk(routes, func(method, pattern string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return nil // HEAD/OPTIONS/... are registered wholesale for Handle() routes
		}
		rg := routeGates{method: method, pattern: pattern, gates: gatesOf(mws)}
		mini := chi.NewRouter()
		mini.With(mws...).MethodFunc(method, pattern, stub)
		rg.handler = mini
		out = append(out, rg)
		return nil
	})
	if err != nil {
		t.Fatalf("walk router: %v", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	if len(out) < 200 {
		t.Fatalf("only %d routes walked; the walk is not seeing the whole API", len(out))
	}
	return out
}

// ssoOpenRoutes extends openRouteGroups with the public SSO sign-in routes.
// They are registered only when Deps.SSO is set, which allRoutes (and so
// TestEveryRouteIsGuarded) does not do; coverageDeps does, so the admin SSO
// provider routes are covered too.
var ssoOpenRoutes = []string{
	// The login page lists the enabled providers before anyone is signed in.
	"GET /api/v1/auth/sso/providers",
	// Top-level browser navigations to and back from the identity provider:
	// the provider's signed response (state + code) is the credential.
	"GET /api/v1/auth/sso/{slug}/login",
	"GET /api/v1/auth/sso/{slug}/callback",
}

// mfaOpenRoutes extends openRouteGroups with the MFA routes registered only
// when Deps.MFA is set (coverageDeps sets it; the admin login-security routes
// carry a gate and so are covered there).
var mfaOpenRoutes = []string{
	// The login page reads whether the instance is SSO-only before anyone is
	// signed in; it carries nothing but that flag.
	"GET /api/v1/auth/login-options",
	// Pre-login enrollment: the account's password is the credential, since
	// policy can require MFA before the account is able to sign in.
	"POST /api/v1/auth/mfa/setup",
	"POST /api/v1/auth/mfa/setup/confirm",
	"POST /api/v1/auth/mfa/setup/passkey/options",
	"POST /api/v1/auth/mfa/setup/passkey/finish",
	// Self-service on the caller's own account, like the other /users/me routes.
	"GET /api/v1/users/me/mfa",
	"POST /api/v1/users/me/mfa/enroll",
	"POST /api/v1/users/me/mfa/confirm",
	"POST /api/v1/users/me/mfa/disable",
	"POST /api/v1/users/me/mfa/recovery-codes",
	// Passkey login, the twin of POST /auth/mfa/verify: the request carries
	// the login challenge token and the authenticator's signed assertion.
	"POST /api/v1/auth/mfa/passkey/options",
	"POST /api/v1/auth/mfa/passkey/verify",
	// Passkey self-service on the caller's own account, like /users/me/mfa.
	"GET /api/v1/users/me/passkeys",
	"POST /api/v1/users/me/passkeys/register/options",
	"POST /api/v1/users/me/passkeys/register/finish",
	"POST /api/v1/users/me/passkeys/verify/options",
	"DELETE /api/v1/users/me/passkeys/{passkeyId}",
	// Signed-in device self-service on the caller's own account.
	"GET /api/v1/users/me/sessions",
	"DELETE /api/v1/users/me/sessions",
	"DELETE /api/v1/users/me/sessions/{sessionId}",
}

// gatesOf returns the guards gates among a route's middlewares.
func gatesOf(mws []func(http.Handler) http.Handler) []gateHandler {
	stub := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	var gates []gateHandler
	for _, mw := range mws {
		if g, ok := mw(stub).(gateHandler); ok {
			gates = append(gates, g)
		}
	}
	return gates
}

// The detector itself: a route with only authentication/other middleware has
// no gate; group-level (r.Use) and inline (r.With) gates are both found.
func TestRouteCoverage_DetectsGates(t *testing.T) {
	g := newGuards(Deps{IAM: newTestIAM(&iamUserStore{})})
	r := chi.NewRouter()
	r.With(httpmw.RequireJSONContentType()).Get("/ungated", func(http.ResponseWriter, *http.Request) {})
	r.With(g.Project(iam.ActionTasksRead)).Get("/inline/{projectId}", func(http.ResponseWriter, *http.Request) {})
	r.Group(func(r chi.Router) {
		r.Use(g.Global(iam.ActionPluginsWrite))
		r.Get("/group", func(http.ResponseWriter, *http.Request) {})
	})
	got := map[string]int{}
	_ = chi.Walk(r, func(method, pattern string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		got[pattern] = len(gatesOf(mws))
		return nil
	})
	want := map[string]int{"/ungated": 0, "/inline/{projectId}": 1, "/group": 1}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %d gates detected, want %d", k, got[k], v)
		}
	}
}

func openRoutes() map[string]bool {
	open := map[string]bool{}
	for _, group := range openRouteGroups {
		for _, r := range group.routes {
			open[r] = true
		}
	}
	for _, r := range ssoOpenRoutes {
		open[r] = true
	}
	for _, r := range mfaOpenRoutes {
		open[r] = true
	}
	return open
}

func TestRouteCoverage_EveryNonOpenRouteDeclaresAGate(t *testing.T) {
	open := openRoutes()
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		switch {
		case open[rt.key()] && len(rt.gates) > 0:
			t.Errorf("%s is listed as open in openRouteGroups but declares a gate — remove it from the list", rt.key())
		case !open[rt.key()] && len(rt.gates) == 0:
			t.Errorf("%s declares no authorization gate — give it a require.* gate in router.go "+
				"(or, if it is open by design, add it to openRouteGroups with a reason)", rt.key())
		}
	}
}

// iamResourceRoutes is the exact set of routes whose IAM gate authorizes
// against something other than project/{projectId} or a platform root:
// every route on one environment, and using one project agent (chat
// sessions). Changing it is a deliberate policy change.
// initiativeRoutes are the routes on one initiative.
var initiativeRoutes = map[string]string{
	"GET /api/v1/initiatives/{initiativeId}":                                     resInitiative,
	"PATCH /api/v1/initiatives/{initiativeId}":                                   resInitiative,
	"DELETE /api/v1/initiatives/{initiativeId}":                                  resInitiative,
	"PUT /api/v1/initiatives/{initiativeId}/projects/{projectId}":                resInitiative,
	"DELETE /api/v1/initiatives/{initiativeId}/projects/{projectId}":             resInitiative,
	"GET /api/v1/initiatives/{initiativeId}/tasks":                               resInitiative,
	"PUT /api/v1/initiatives/{initiativeId}/projects/{projectId}/tasks/{taskId}": resInitiative,
	"DELETE /api/v1/initiatives/{initiativeId}/tasks/{taskId}":                   resInitiative,
}

// projectGroupRoutes are the routes on one project group, and those that put a
// project into one.
var projectGroupRoutes = map[string]string{
	"PATCH /api/v1/project-groups/{groupId}":                   resProjectGroup,
	"DELETE /api/v1/project-groups/{groupId}":                  resProjectGroup,
	"GET /api/v1/project-groups/{groupId}/members":             resProjectGroup,
	"PUT /api/v1/project-groups/{groupId}/members/{accountId}": resProjectGroup,
	"POST /api/v1/projects":                                    resProjectCreate,
	"PUT /api/v1/projects/{projectId}/group":                   resProjectMove,
}

// globalChatRoutes are the routes of a chat with one global agent.
var globalChatRoutes = map[string]string{
	"GET /api/v1/agents/{agentId}/chat-sessions":                   resGlobalAgent,
	"POST /api/v1/agents/{agentId}/chat-sessions":                  resGlobalAgent,
	"POST /api/v1/agents/chat-sessions/{sessionId}/messages":       resGlobalChatSession,
	"GET /api/v1/agents/conversations/{conversationId}":            resConversationByID,
	"GET /api/v1/agents/conversations/{conversationId}/events":     resConversationByID,
	"POST /api/v1/agents/conversations/{conversationId}/stop":      resConversationByID,
	"POST /api/v1/agents/conversations/{conversationId}/pause":     resConversationByID,
	"POST /api/v1/agents/conversations/{conversationId}/heartbeat": resConversationByID,
	"POST /api/v1/agents/conversations/{conversationId}/messages":  resConversationByID,
	"PATCH /api/v1/agents/conversations/{conversationId}":          resConversationByID,
	"DELETE /api/v1/agents/conversations/{conversationId}":         resConversationByID,
}

var iamResourceRoutes = mergeRoutes(roleRoutes, initiativeRoutes, projectGroupRoutes, globalChatRoutes, map[string]string{
	"GET /api/v1/agents/me/conversations/{conversationId}":                                                                                    resConversationByID,
	"GET /api/v1/agents/me/conversations/{conversationId}/events":                                                                             resConversationByID,
	"POST /api/v1/agents/conversations/{conversationId}/permission-requests/{requestId}/answer":                                               resConversationByID,
	"GET /api/v1/projects/{projectId}/agents/{agentId}/chat-sessions":                                                                         resAgent,
	"POST /api/v1/projects/{projectId}/agents/{agentId}/chat-sessions":                                                                        resAgent,
	"POST /api/v1/projects/{projectId}/agents/{agentId}/chat-sessions/{sessionId}/messages":                                                   resAgent,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}":                                                                           resEnvironment,
	"PATCH /api/v1/projects/{projectId}/environments/{environmentId}":                                                                         resEnvironment,
	"DELETE /api/v1/projects/{projectId}/environments/{environmentId}":                                                                        resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/start":                                                                    resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/stop":                                                                     resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/restart":                                                                  resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/heartbeat":                                                                resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/verify-cli-login":                                                         resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/stats-ticket":                                                             resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/folders":                                                                   resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/folders":                                                                  resEnvironment,
	"DELETE /api/v1/projects/{projectId}/environments/{environmentId}/folders/{folderId}":                                                     resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/browse":                                                                    resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/ssh-keys":                                                                  resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/ssh-keys":                                                                 resEnvironment,
	"DELETE /api/v1/projects/{projectId}/environments/{environmentId}/ssh-keys/{keyId}":                                                       resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards":                                                             resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards":                                                            resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}":                                             resEnvironment,
	"DELETE /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}":                                          resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/terminal-ticket":                                                          resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/":                                resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/":                               resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/upload-url":                     resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}":                  resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/complete-upload": resEnvironment,
	"GET /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/screenshot-url":   resEnvironment,
	"PATCH /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/resolve":        resEnvironment,
	"PATCH /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/reopen":         resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/comments":        resEnvironment,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/create-task":     resEnvironment,
})

// entityRouteResource returns the resource a route on one task, document,
// sprint or view must be authorized on: every route whose path names the entity
// (including nested ones such as a task's comments). A view's task-positions
// act on tasks, not on the view, and stay project-gated.
func entityRouteResource(pattern string) (string, bool) {
	switch {
	case strings.HasPrefix(pattern, "/api/v1/initiatives"):
		// An initiative route is authorized on the initiative, also when its
		// path names a task to unlink (see initiativeRoutes).
		return "", false
	// Admin routes naming one entity. A user's login-security settings are
	// the exception: settings.security has no per-user resource.
	case strings.Contains(pattern, "/admin/users/{userId}") && !strings.HasSuffix(pattern, "/mfa") && !strings.HasSuffix(pattern, "/allowed-cidrs") && !strings.HasSuffix(pattern, "/roles"):
		return resUser, true
	case strings.Contains(pattern, "/admin/agents/{agentId}"):
		return resGlobalAgent, true
	case strings.Contains(pattern, "/admin/plugins/{pluginId}"):
		return resPlugin, true
	case strings.HasPrefix(pattern, "/api/v1/admin/plugin-extension-settings"):
		return resPluginInBody, true
	case strings.Contains(pattern, "/git/identities/{identityId}"):
		return resGitIdentity, true
	case strings.Contains(pattern, "/tasks/{taskId}"), strings.Contains(pattern, "/task-positions/{taskId}"), strings.Contains(pattern, "/tasks/by-number/"), strings.Contains(pattern, "/tasks/by-key/"):
		return resTask, true
	case strings.Contains(pattern, "/projects/{projectId}/agents/{agentId}"):
		return resAgent, true
	case strings.Contains(pattern, "/projects/{projectId}/automations/{automationId}"):
		return resWorkflow, true
	case strings.Contains(pattern, "/projects/{projectId}/conversations/{conversationId}"):
		return resConversation, true
	case strings.Contains(pattern, "/projects/{projectId}/annotations/{annotationId}"):
		// (The routes nested under a port forward are authorized on the
		// annotation as well as the environment: see annotationRoutesAreEntityGated.)
		return resAnnotation, true
	case strings.Contains(pattern, "/docs/{docId}"):
		return resDoc, true
	case strings.Contains(pattern, "/sprints/{sprintId}"):
		return resSprint, true
	case strings.Contains(pattern, "/views/{viewId}") && !strings.Contains(pattern, "/task-positions"):
		return resView, true
	}
	return "", false
}

func mergeRoutes(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// roleRoutes pins the resource every IAM roles/attachments route authorizes
// against (the first gate that is neither a project nor a platform-root gate).
// Routes missing here are gated on project/{projectId} or a platform root; the
// collection routes of the platform roles are gated on the platform root
// "role/*" (a Global gate).
var roleRoutes = map[string]string{
	"GET /api/v1/admin/roles/{roleId}":                                              resRole,
	"PUT /api/v1/admin/roles/{roleId}":                                              resRole,
	"DELETE /api/v1/admin/roles/{roleId}":                                           resRole,
	"PUT /api/v1/admin/roles/{roleId}/default":                                      resRole,
	"GET /api/v1/admin/users/{userId}/roles":                                        resUser,
	"GET /api/v1/admin/service-accounts/{serviceAccountId}/roles":                   resServiceAccount,
	"GET /api/v1/admin/service-accounts/{serviceAccountId}":                         resServiceAccount,
	"PATCH /api/v1/admin/service-accounts/{serviceAccountId}":                       resServiceAccount,
	"DELETE /api/v1/admin/service-accounts/{serviceAccountId}":                      resServiceAccount,
	"GET /api/v1/admin/service-accounts/{serviceAccountId}/api-keys":                resServiceAccount,
	"POST /api/v1/admin/service-accounts/{serviceAccountId}/api-keys":               resServiceAccount,
	"DELETE /api/v1/admin/service-accounts/{serviceAccountId}/api-keys/{keyId}":     resServiceAccount,
	"POST /api/v1/admin/service-accounts/{serviceAccountId}/avatar/initiate-upload": resServiceAccount,
	"POST /api/v1/admin/service-accounts/{serviceAccountId}/avatar/complete-upload": resServiceAccount,
	"DELETE /api/v1/admin/service-accounts/{serviceAccountId}/avatar":               resServiceAccount,
	"PUT /api/v1/admin/service-accounts/{serviceAccountId}/roles":                   resServiceAccount,
	"GET /api/v1/admin/agents/{agentId}/roles":                                      resGlobalAgent,
	"PUT /api/v1/admin/agents/{agentId}/roles":                                      resGlobalAgent,
	"GET /api/v1/projects/{projectId}/roles/":                                       resProjectRoleCollection,
	"POST /api/v1/projects/{projectId}/roles/":                                      resProjectRoleCollection,
	"GET /api/v1/projects/{projectId}/roles/{roleId}":                               resProjectRole,
	"PUT /api/v1/projects/{projectId}/roles/{roleId}":                               resProjectRole,
	"DELETE /api/v1/projects/{projectId}/roles/{roleId}":                            resProjectRole,
}

// assignGates pins exactly which routes carry the role-assignment gate
// (roles:assign on the resource of each role added or removed) and in which
// scope. Every route that changes who holds a role must be listed. A route
// with several gates lists them comma-joined, in declaration order.
var assignGates = map[string]string{
	"PUT /api/v1/admin/users/{userId}/roles":                      resAssignRoles,
	"PUT /api/v1/admin/service-accounts/{serviceAccountId}/roles": resAssignRoles,
	"PUT /api/v1/admin/agents/{agentId}/roles":                    resAssignRoles,
	"PUT /api/v1/projects/{projectId}/members/{memberId}/roles":   resAssignProjectRoles,
	"POST /api/v1/projects/{projectId}/members/":                  resAssignProjectRoles,
	"POST /api/v1/projects/{projectId}/agents/":                   resAssignProjectRoles,
	"POST /api/v1/projects/{projectId}/config-bundles/apply":      resAssignProjectRoles,
	"PUT /api/v1/project-groups/{groupId}/members/{accountId}":    resAssignGroupRoles,
}

// assignBody is a body naming one role, so the assignment gate has something
// to authorize in the behavioural sweep.
const assignBody = `{"role_ids":["11111111-1111-1111-1111-111111111111"]}`

// fixedRoles is a lookup where no target holds a role, except in a project group,
// and one role is the default.
type fixedRoles struct{}

func (fixedRoles) AccountRoleIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (fixedRoles) MemberRoleIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

// groupRoleHeld is the role everybody holds in every project group. Only
// groupAccount is in one, heldGroup.
var (
	groupRoleHeld = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	heldGroup     = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	groupAccount  = uuid.MustParse("44444444-4444-4444-4444-444444444444")
)

func (fixedRoles) GroupRoleIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{groupRoleHeld}, nil
}

func (fixedRoles) GroupGrants(_ context.Context, accountID string) ([]iam.GroupGrant, error) {
	if accountID != groupAccount.String() {
		return nil, nil
	}
	return []iam.GroupGrant{{GroupID: heldGroup.String(), RoleID: groupRoleHeld.String()}}, nil
}

// The default role's policy is left nil, so no caller covers it by permissions.
func (fixedRoles) DefaultRole(context.Context) (iam.Grant, error) {
	return iam.Grant{RoleID: "00000000-0000-0000-0000-000000000001"}, nil
}

// noFileAreas places every node outside Documentation.
type noFileAreas struct{}

func (noFileAreas) FileNodeArea(context.Context, uuid.UUID) (string, bool, error) {
	return "", false, nil
}

// TaskFolder places every node outside the tasks' folders.
func (noFileAreas) TaskFolder(context.Context, uuid.UUID, uuid.UUID) (*filedom.TaskFolder, error) {
	return nil, nil
}

// noDocTrees holds no documentation folder or document.
type noDocTrees struct{}

func (noDocTrees) DocTree(context.Context, uuid.UUID, uuid.UUID) (*docdom.Tree, error) {
	return nil, nil
}

func (noDocTrees) DocFolderAncestors(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

// isAttrsGate reports whether resource names a request-attribute gate, which
// sits after the route's action gate and authorizes what the request names.
func isAttrsGate(resource string) bool {
	return resource == resTaskAttrs || resource == resDocAttrs || resource == resTaskPositionItems || resource == resTaskLinkTarget ||
		resource == resTaskBulkChange || resource == resTaskBulkItems ||
		resource == resViewAttrs || resource == resViewReorderItems || resource == resDocView ||
		resource == resFileDocsArea || resource == resFileTask || resource == resFileIntoTask || resource == resDocTree || resource == resConfigBundleExport
}

func isAssignGate(resource string) bool {
	return resource == resAssignRoles || resource == resAssignProjectRoles || resource == resAssignGroupRoles
}

// noEnvironment is a lookup for agents and sessions that have no environment.
type noEnvironment struct{}

// noConversations resolves every conversation as missing.
type noConversations struct{}

func (noConversations) FindConversationByID(context.Context, uuid.UUID) (*agentdom.AgentConversation, error) {
	return nil, agentdom.ErrConversationNotFound
}

// noChatSessions resolves every chat session as missing.
type noChatSessions struct{}

func (noChatSessions) FindChatSessionByID(context.Context, uuid.UUID) (*agentdom.AgentChatSession, error) {
	return nil, agentdom.ErrChatSessionNotFound
}

// noTaskNumbers resolves every task number or key as missing.
type noTaskNumbers struct{}

func (noTaskNumbers) FindTaskByNumber(context.Context, uuid.UUID, int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}

func (noTaskNumbers) FindTaskByKey(context.Context, string, int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}

func (noEnvironment) DefaultEnvironmentID(context.Context, uuid.UUID, uuid.UUID) (*uuid.UUID, error) {
	return nil, nil
}

func (noEnvironment) IsGlobalAgent(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

func (noEnvironment) SessionEnvironmentID(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*uuid.UUID, error) {
	return nil, nil
}

// The environment a chat runs in is authorized on exactly these two routes
// (in addition to their agent gate): starting a chat, and sending into one.
var chatEnvironmentRoutes = map[string]string{
	"POST /api/v1/projects/{projectId}/agents/{agentId}/chat-sessions":                      resChatEnvironment,
	"POST /api/v1/projects/{projectId}/agents/{agentId}/chat-sessions/{sessionId}/messages": resSessionEnvironment,
}

func TestRouteCoverage_ChatEnvironmentGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			if g.resource == resChatEnvironment || g.resource == resSessionEnvironment {
				got = append(got, g.resource)
			}
		}
		want, ok := chatEnvironmentRoutes[rt.key()]
		switch {
		case ok && (len(got) != 1 || got[0] != want):
			t.Errorf("%s: environment gates %v, want [%s]", rt.key(), got, want)
		case !ok && len(got) > 0:
			t.Errorf("%s: unexpected chat environment gate %v", rt.key(), got)
		}
		if ok {
			seen[rt.key()] = true
		}
	}
	for k := range chatEnvironmentRoutes {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

func TestRouteCoverage_IAMResources(t *testing.T) {
	deps := coverageDeps(newTestIAM(&iamUserStore{}))
	seen := map[string]bool{}
	for _, rt := range walkGates(t, deps) {
		want, special := iamResourceRoutes[rt.key()]
		if !special {
			want, special = entityRouteResource(rt.pattern)
		}
		seen[rt.key()] = true
		var child []string
		for _, g := range rt.gates {
			if g.resource != resProject && g.resource != resPlatform && g.resource != resControl && g.resource != resDefaultRole && !isAssignGate(g.resource) && !isAttrsGate(g.resource) {
				child = append(child, g.resource)
			}
		}
		switch {
		case special && (len(child) == 0 || child[0] != want):
			t.Errorf("%s: IAM gates %v, want one on %s", rt.key(), child, want)
		case !special && len(child) > 0:
			t.Errorf("%s: unexpected resource-level IAM gate %v — add it to iamResourceRoutes if intended", rt.key(), child)
		}
		// Every route on one annotation, however it is reached, is authorized
		// on the annotation itself.
		if strings.Contains(rt.pattern, "/annotations/{annotationId}") {
			hasAnnotationGate := false
			for _, c := range child {
				hasAnnotationGate = hasAnnotationGate || c == resAnnotation
			}
			if !hasAnnotationGate {
				t.Errorf("%s acts on one annotation but is not authorized on %s (gates %v)", rt.key(), resAnnotation, child)
			}
		}
		// Every route on one environment must be authorized on it.
		if strings.Contains(rt.pattern, "/environments/{environmentId}") && !special {
			t.Errorf("%s acts on one environment but is not authorized on %s", rt.key(), resEnvironment)
		}
	}
	for k := range iamResourceRoutes {
		if !seen[k] {
			t.Errorf("iamResourceRoutes lists %q, which is not a registered route", k)
		}
	}
}

// Behavioural sweep: every gated route refuses an authenticated caller with
// no grants (403) and an anonymous one (401), and a "*" holder passes every
// gate — so every gate's resource resolves on a well-formed URL.
func TestRouteCoverage_Behaviour(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	open := openRoutes()
	call := func(rt routeGates, auth bool) *httptest.ResponseRecorder {
		var body io.Reader
		if _, ok := assignGates[rt.key()]; ok {
			body = strings.NewReader(assignBody)
		}
		req := httptest.NewRequestWithContext(t.Context(), rt.method, concretePath(rt.pattern), body)
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		return rec
	}

	nobody := walkGates(t, coverageDeps(newTestIAM(&iamUserStore{})))
	for _, rt := range nobody {
		if open[rt.key()] {
			continue
		}
		if rec := call(rt, true); rec.Code != http.StatusForbidden || errorCodeOf(rec) != "FORBIDDEN" {
			t.Errorf("%s: authenticated caller with no IAM grants got %d %q, want 403 FORBIDDEN", rt.key(), rec.Code, errorCodeOf(rec))
		}
		if rec := call(rt, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: anonymous caller got %d, want 401", rt.key(), rec.Code)
		}
	}

	star := newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}})
	for _, rt := range walkGates(t, coverageDeps(star)) {
		if open[rt.key()] {
			continue
		}
		if rec := call(rt, true); rec.Code != http.StatusNoContent {
			t.Errorf("%s: \"*\" holder got %d %q, want 204", rt.key(), rec.Code, errorCodeOf(rec))
		}
	}
}

func TestRouteCoverage_AssignGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			if isAssignGate(g.resource) {
				got = append(got, g.resource)
			}
		}
		want, ok := assignGates[rt.key()]
		if ok {
			seen[rt.key()] = true
		}
		if ok != (len(got) > 0) || (ok && strings.Join(got, ",") != want) {
			t.Errorf("%s: assignment gates %v, want [%s]", rt.key(), got, want)
		}
	}
	for k := range assignGates {
		if !seen[k] {
			t.Errorf("assignGates lists %q, which is not a registered route", k)
		}
	}
}

// Routes that manage members or agents keep their own action gate next to the
// assignment gate: a caller holding only roles:assign cannot add a member or
// a project agent. Changing an existing member's roles is the exception: that
// route needs only roles:assign (per role).
func TestRouteCoverage_AssignRoutesKeepTheirActionGate(t *testing.T) {
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		scope, ok := assignGates[rt.key()]
		if !ok {
			continue
		}
		other := 0
		for _, g := range rt.gates {
			if !isAssignGate(g.resource) {
				other++
			}
		}
		if rt.key() == "PUT /api/v1/projects/{projectId}/members/{memberId}/roles" {
			if other != 0 {
				t.Errorf("%s must be gated by roles:assign alone, found %d other gates", rt.key(), other)
			}
			continue
		}
		if scope == resAssignProjectRoles && other == 0 {
			t.Errorf("%s has only the assignment gate; project routes also need their members/agents action gate", rt.key())
		}
		if rt.key() == "PUT /api/v1/admin/agents/{agentId}/roles" && other == 0 {
			t.Errorf("%s lost its agents:write gate on the agent", rt.key())
		}
	}
}

// The role editor helpers are open to any authenticated caller: unauthenticated
// callers get 401, and a caller with no grants is let in (except a simulation
// that names a principal, which exposes that principal's grants).
func TestRouteCoverage_RoleHelpersAreAuthenticatedOnly(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	routes := map[string]routeGates{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		routes[rt.key()] = rt
	}
	call := func(key, body string, auth bool) *httptest.ResponseRecorder {
		rt, ok := routes[key]
		if !ok {
			t.Fatalf("route %q is not registered", key)
		}
		req := httptest.NewRequestWithContext(t.Context(), rt.method, concretePath(rt.pattern), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		return rec
	}
	for _, key := range []string{
		"GET /api/v1/roles/actions", "GET /api/v1/roles/attribute-schema",
		"POST /api/v1/roles/validate", "POST /api/v1/roles/simulate",
	} {
		if rec := call(key, "{}", false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s anonymous: %d, want 401", key, rec.Code)
		}
		if rec := call(key, "{}", true); rec.Code != http.StatusNoContent {
			t.Errorf("%s authenticated without grants: %d, want 204", key, rec.Code)
		}
	}
	named := `{"principal":{"type":"user","id":"` + uuid.NewString() + `"}}`
	if rec := call("POST /api/v1/roles/simulate", named, true); rec.Code != http.StatusForbidden {
		t.Errorf("simulate naming a principal without roles:read: %d, want 403", rec.Code)
	}
}

func TestRouteCoverage_IssueListRequiresGitRead(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	pid := uuid.NewString()
	key := "GET /api/v1/projects/{projectId}/git/repositories/{repositoryId}/issues"
	call := func(grants []iam.Grant, authenticated bool) int {
		for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants}))) {
			if rt.key() != key {
				continue
			}
			req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/projects/"+pid+"/git/repositories/"+uuid.NewString()+"/issues", nil)
			if authenticated {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			return rec.Code
		}
		t.Fatal("issue list route not registered")
		return 0
	}
	if got := call(nil, false); got != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", got)
	}
	if got := call(nil, true); got != http.StatusForbidden {
		t.Fatalf("no permission: %d", got)
	}
	if got := call([]iam.Grant{projectRole(pid, allow([]string{"git:read"}, "project/"+pid+"/*"))}, true); got != http.StatusNoContent {
		t.Fatalf("git:read: %d", got)
	}
	if got := call([]iam.Grant{projectRole(pid, allow([]string{"git:write"}, "project/"+pid+"/*"))}, true); got != http.StatusForbidden {
		t.Fatalf("git:write only: %d", got)
	}
}

// The project mirror of the role editor helpers: each is gated on
// roles:read on project/{projectId} (pinned individually), and the simulation
// additionally goes through the principal guard (not a marked gate, so it is
// exercised behaviourally below).
func TestRouteCoverage_ProjectRoleHelperRoutes(t *testing.T) {
	want := []string{
		"GET /api/v1/projects/{projectId}/roles/actions",
		"GET /api/v1/projects/{projectId}/roles/attribute-schema",
		"POST /api/v1/projects/{projectId}/roles/validate",
		"POST /api/v1/projects/{projectId}/roles/simulate",
	}
	routes := map[string]routeGates{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		routes[rt.key()] = rt
	}
	for _, key := range want {
		rt, ok := routes[key]
		if !ok {
			t.Errorf("%s is not registered", key)
			continue
		}
		if len(rt.gates) != 1 || rt.gates[0].resource != resProject {
			t.Errorf("%s: gates %+v, want exactly one on %s", key, rt.gates, resProject)
		}
	}
}

// R1: a project-scoped roles:read holder may simulate a bare policy but not
// with a named principal (that would expose any account's grants); a holder of
// roles:read on role/* may.
func TestRouteCoverage_ProjectSimulatePrincipalNeedsPlatformRolesRead(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	pid := uuid.NewString()
	call := func(grants []iam.Grant, body string) int {
		deps := coverageDeps(newTestIAM(&iamUserStore{grants: grants}))
		for _, rt := range walkGates(t, deps) {
			if rt.key() != "POST /api/v1/projects/{projectId}/roles/simulate" {
				continue
			}
			req := httptest.NewRequestWithContext(t.Context(), rt.method, "/api/v1/projects/"+pid+"/roles/simulate", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			return rec.Code
		}
		t.Fatal("route not registered")
		return 0
	}
	projectReader := []iam.Grant{projectRole(pid, allow([]string{"roles:read"}, "project/"+pid+"/*"))}
	platformReader := []iam.Grant{platformRole(allow([]string{"roles:read"}, "role/*", "project/"+pid))}
	bare := `{"action":"a:b","resource":"*"}`
	named := `{"principal":{"type":"user","id":"` + uuid.NewString() + `"},"action":"a:b","resource":"*"}`
	if got := call(projectReader, bare); got != http.StatusNoContent {
		t.Errorf("project reader, no principal: %d, want pass", got)
	}
	if got := call(projectReader, named); got != http.StatusForbidden {
		t.Errorf("project reader naming a principal: %d, want 403", got)
	}
	if got := call(platformReader, named); got != http.StatusNoContent {
		t.Errorf("platform roles:read holder naming a principal: %d, want pass", got)
	}
}

// A role can name one task, document, sprint or view: the by-id routes are
// authorized on the entity, so a Deny on it blocks every route on it (reads,
// writes and nested resources) and leaves its siblings alone.
// idParam is the URL parameter naming a kind's id (automations are "workflow"
// resources addressed by automationId).
func idParam(kind string) string {
	if kind == "workflow" {
		return "automationId"
	}
	return kind + "Id"
}

func TestEntityRoutesHonourPerEntityPolicy(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, blocked, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	cases := []struct {
		kind, collection, actionRead, actionWrite string
	}{
		{"task", "tasks", "tasks:read", "tasks:write"},
		{"doc", "docs", "docs:read", "docs:write"},
		{"sprint", "sprints", "sprints:read", "sprints:write"},
		{"view", "views", "views:read", "views:write"},
		{"agent", "agents", "agents:read", "agents:write"},
		{"workflow", "automations", "workflows:read", "workflows:write"},
		{"conversation", "conversations", "conversations:read", "conversations:write"},
		{"annotation", "annotations", "annotations:read", "annotations:write"},
	}
	for _, c := range cases {
		actions := []string{c.actionRead, c.actionWrite}
		if c.kind == "task" {
			actions = append(actions, "tasks:delete", "tasks:comment")
		}
		entityActions := append([]string{"conversations:read", "conversations:write"}, actions...)
		grants := []iam.Grant{projectRole(project,
			allow(actions, "project/"+project),
			allow(entityActions, "project/"+project+"/"+c.kind+"/*"),
			deny(entityActions, "project/"+project+"/"+c.kind+"/"+blocked),
		),
			// Grant the extra workspace actions for an agent's Git identity
			// and a task's initiatives. Only the entity policy varies here.
			platformRole(allow([]string{"git.identities:manage"}, "git_identity/*")),
			platformRole(allow([]string{"initiatives:read"}, "initiative/*")),
		}
		grants = append(grants, projectRole(project, allow([]string{"git:read", "git:write"}, "project/"+project)))
		routes := walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants})))
		checked := 0
		for _, rt := range routes {
			res, ok := entityRouteResource(rt.pattern)
			// (by-number is covered in the middleware tests: its number
			// resolves to an id through a lookup.)
			if !ok || !strings.Contains(res, "/"+c.kind+"/") || strings.Contains(rt.pattern, "by-number") || strings.Contains(rt.pattern, "by-key") {
				continue
			}
			for id, want := range map[string]int{blocked: http.StatusForbidden, other: http.StatusNoContent} {
				path := routeParamRe.ReplaceAllStringFunc(strings.ReplaceAll(rt.pattern, "*", "x"), func(p string) string {
					switch p {
					case "{projectId}":
						return project
					case "{" + idParam(c.kind) + "}":
						return id
					}
					return "11111111-1111-1111-1111-111111111111"
				})
				req := httptest.NewRequestWithContext(t.Context(), rt.method, path, nil)
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				rt.handler.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("%s %s: got %d, want %d", rt.method, path, rec.Code, want)
				}
			}
			checked++
		}
		if checked == 0 {
			t.Errorf("no %s routes were exercised", c.kind)
		}
	}
}

// The routes nested under a port forward act on one annotation: besides the
// environment, a Deny on the annotation (or a role that does not name it)
// blocks every one of them, and its siblings stay reachable.
func TestAnnotationRoutesNestedUnderPortForwardHonourPerAnnotationPolicy(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, env, blocked, other := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	acts := []string{"annotations:read", "annotations:write", "annotations:resolve", "tasks:write"}
	grants := []iam.Grant{projectRole(project,
		allow(acts, "project/"+project, "project/"+project+"/environment/"+env, "project/"+project+"/annotation/*",
			// create-task also authorizes the task it would create
			"project/"+project+"/task/*"),
		deny(acts, "project/"+project+"/annotation/"+blocked),
	)}
	checked := 0
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants}))) {
		if !strings.Contains(rt.pattern, "/port-forwards/{portForwardId}/annotations/{annotationId}") {
			continue
		}
		for id, want := range map[string]int{blocked: http.StatusForbidden, other: http.StatusNoContent} {
			path := routeParamRe.ReplaceAllStringFunc(rt.pattern, func(p string) string {
				switch p {
				case "{projectId}":
					return project
				case "{environmentId}":
					return env
				case "{annotationId}":
					return id
				}
				return "11111111-1111-1111-1111-111111111111"
			})
			req := httptest.NewRequestWithContext(t.Context(), rt.method, path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			if rec.Code != want {
				t.Errorf("%s %s: got %d, want %d", rt.method, path, rec.Code, want)
			}
		}
		checked++
	}
	if checked != 7 {
		t.Errorf("exercised %d nested annotation routes, want 7", checked)
	}
}

// A bulk task-position update names its tasks in the body: each one is
// authorized (tasks:write on the task), so one Deny refuses the whole request.
func TestBulkTaskPositionsAuthorizeEveryNamedTask(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, view, blocked, other := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	grants := []iam.Grant{projectRole(project,
		allow([]string{"tasks:write"}, "project/"+project, "project/"+project+"/task/*"),
		deny([]string{"tasks:write"}, "project/"+project+"/task/"+blocked),
	)}
	var rt *routeGates
	routes := walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants})))
	for i := range routes {
		if routes[i].key() == "PUT /api/v1/projects/{projectId}/views/{viewId}/task-positions" {
			rt = &routes[i]
		}
	}
	if rt == nil {
		t.Fatal("bulk task-positions route is not registered")
	}
	item := func(id string) string { return `{"task_id":"` + id + `","position":1}` }
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"allowed task":                   {`{"items":[` + item(other) + `]}`, http.StatusNoContent},
		"denied task":                    {`{"items":[` + item(blocked) + `]}`, http.StatusForbidden},
		"denied among many":              {`{"items":[` + item(other) + `,` + item(blocked) + `]}`, http.StatusForbidden},
		"malformed is the handler's 400": {`not json`, http.StatusNoContent},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut,
			"/api/v1/projects/"+project+"/views/"+view+"/task-positions", strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", name, rec.Code, c.want)
		}
	}
}

// The bulk task routes name their tasks in task_ids: each carries the gate that
// authorizes every named task (and, for an update, the attributes it sets).
var taskBulkGates = map[string]string{
	"POST /api/v1/projects/{projectId}/tasks/bulk-update": resTaskBulkChange,
	"POST /api/v1/projects/{projectId}/tasks/bulk-delete": resTaskBulkItems,
}

func TestRouteCoverage_TaskBulkGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			if g.resource == resTaskBulkChange || g.resource == resTaskBulkItems {
				got = append(got, g.resource)
			}
		}
		want, ok := taskBulkGates[rt.key()]
		switch {
		case ok && (len(got) != 1 || got[0] != want):
			t.Errorf("%s: bulk task gates %v, want [%s]", rt.key(), got, want)
		case !ok && len(got) > 0:
			t.Errorf("%s: unexpected bulk task gate %v", rt.key(), got)
		}
		if ok {
			seen[rt.key()] = true
		}
	}
	for k := range taskBulkGates {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

// A bulk delete names its tasks in task_ids: one Deny refuses the whole request.
func TestBulkTaskDeleteAuthorizesEveryNamedTask(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, blocked, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	grants := []iam.Grant{projectRole(project,
		allow([]string{"tasks:delete"}, "project/"+project, "project/"+project+"/task/*"),
		deny([]string{"tasks:delete"}, "project/"+project+"/task/"+blocked),
	)}
	var rt *routeGates
	routes := walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants})))
	for i := range routes {
		if routes[i].key() == "POST /api/v1/projects/{projectId}/tasks/bulk-delete" {
			rt = &routes[i]
		}
	}
	if rt == nil {
		t.Fatal("bulk-delete route is not registered")
	}
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"allowed task":      {`{"task_ids":["` + other + `"]}`, http.StatusNoContent},
		"denied task":       {`{"task_ids":["` + blocked + `"]}`, http.StatusForbidden},
		"denied among many": {`{"task_ids":["` + other + `","` + blocked + `"]}`, http.StatusForbidden},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
			"/api/v1/projects/"+project+"/tasks/bulk-delete", strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", name, rec.Code, c.want)
		}
	}
}

// Creating and reordering views authorize the views they touch, not just the
// project: the sprint of a new view comes from the query, and a reorder names
// its views in the body.
var viewAttrGates = map[string]string{
	"POST /api/v1/projects/{projectId}/views/":         resViewAttrs,
	"PUT /api/v1/projects/{projectId}/views/positions": resViewReorderItems,
}

func TestRouteCoverage_ViewAttrGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			if g.resource == resViewAttrs || g.resource == resViewReorderItems {
				got = append(got, g.resource)
			}
		}
		want, ok := viewAttrGates[rt.key()]
		switch {
		case ok && (len(got) != 1 || got[0] != want):
			t.Errorf("%s: view attribute gates %v, want [%s]", rt.key(), got, want)
		case !ok && len(got) > 0:
			t.Errorf("%s: unexpected view attribute gate %v", rt.key(), got)
		}
		if ok {
			seen[rt.key()] = true
		}
	}
	for k := range viewAttrGates {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

func TestRouteCoverage_ConfigBundleExportGate(t *testing.T) {
	const wantRoute = "POST /api/v1/projects/{projectId}/config-bundles/export"
	seen := false
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			if g.resource == resConfigBundleExport {
				got = append(got, g.resource)
			}
		}
		if rt.key() == wantRoute {
			seen = true
			if len(got) != 1 || got[0] != resConfigBundleExport {
				t.Errorf("%s: config-bundle export gates %v, want [%s]", rt.key(), got, resConfigBundleExport)
			}
		} else if len(got) > 0 {
			t.Errorf("%s: unexpected config-bundle export gate %v", rt.key(), got)
		}
	}
	if !seen {
		t.Errorf("%q is not a registered route", wantRoute)
	}
}

// Listing or creating the notes of a note view (view_id) also needs read
// access to the view itself, so its notes follow the view's access.
var docViewGates = map[string]bool{
	"GET /api/v1/projects/{projectId}/docs/":  true,
	"POST /api/v1/projects/{projectId}/docs/": true,
}

func TestRouteCoverage_DocViewGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		got := 0
		for _, g := range rt.gates {
			if g.resource == resDocView {
				got++
			}
		}
		switch {
		case docViewGates[rt.key()] && got != 1:
			t.Errorf("%s: %d note view gates, want 1", rt.key(), got)
		case !docViewGates[rt.key()] && got > 0:
			t.Errorf("%s: unexpected note view gate", rt.key())
		}
		if docViewGates[rt.key()] {
			seen[rt.key()] = true
		}
	}
	for k := range docViewGates {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

// The repository picker lists what a credential can see on the platform, so it
// needs git:write like linking does; git:read alone must not reach it.
func TestRouteCoverage_RepositoryPickerRequiresGitWrite(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	pid := uuid.NewString()
	key := "GET /api/v1/projects/{projectId}/git/connections/{identityId}/repositories"
	call := func(grants []iam.Grant, authenticated bool) int {
		for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{grants: grants}))) {
			if rt.key() != key {
				continue
			}
			req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/projects/"+pid+"/git/connections/"+uuid.NewString()+"/repositories", nil)
			if authenticated {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			return rec.Code
		}
		t.Fatal("repository picker route not registered")
		return 0
	}
	if got := call(nil, false); got != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", got)
	}
	if got := call(nil, true); got != http.StatusForbidden {
		t.Fatalf("no permission: %d", got)
	}
	if got := call([]iam.Grant{projectRole(pid, allow([]string{"git:read"}, "project/"+pid+"/*"))}, true); got != http.StatusForbidden {
		t.Fatalf("git:read only: %d", got)
	}
	if got := call([]iam.Grant{projectRole(pid, allow([]string{"git:write"}, "project/"+pid+"/*"))}, true); got != http.StatusNoContent {
		t.Fatalf("git:write: %d", got)
	}
}

// Every route that creates or changes a task authorizes the sprint, status,
// type and assignees its body names, so a role conditioned on them (the
// Analyst's Refinement-only grant) cannot be side-stepped by another route.
var taskAttrGateRoutes = map[string]bool{
	"POST /api/v1/projects/{projectId}/tasks/":          true,
	"PATCH /api/v1/projects/{projectId}/tasks/{taskId}": true,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/create-task": true,
}

func TestRouteCoverage_TaskAttrGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		n := 0
		for _, g := range rt.gates {
			if g.resource == resTaskAttrs {
				n++
			}
		}
		switch {
		case taskAttrGateRoutes[rt.key()] && n != 1:
			t.Errorf("%s: %d task attribute gates, want 1", rt.key(), n)
		case !taskAttrGateRoutes[rt.key()] && n > 0:
			t.Errorf("%s: unexpected task attribute gate", rt.key())
		}
		if taskAttrGateRoutes[rt.key()] {
			seen[rt.key()] = true
		}
	}
	for k := range taskAttrGateRoutes {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

// Every project file route that names a node or a destination also carries the
// docs-area gate (the general scope has none, there is no Documentation there).
var fileDocsGates = map[string]int{
	"GET /api/v1/projects/{projectId}/files/nodes":                       1,
	"GET /api/v1/projects/{projectId}/files/nodes/{nodeId}":              1,
	"GET /api/v1/projects/{projectId}/files/nodes/{nodeId}/path":         1,
	"GET /api/v1/projects/{projectId}/files/nodes/{nodeId}/download-url": 1,
	"GET /api/v1/projects/{projectId}/files/nodes/{nodeId}/relations":    1,
	"POST /api/v1/projects/{projectId}/files/nodes/{nodeId}/open":        1,
	"PUT /api/v1/projects/{projectId}/files/nodes/{nodeId}/star":         1,
	"POST /api/v1/projects/{projectId}/files/folders":                    1,
	"PATCH /api/v1/projects/{projectId}/files/nodes/{nodeId}":            1,
	"DELETE /api/v1/projects/{projectId}/files/nodes/{nodeId}":           1,
	"POST /api/v1/projects/{projectId}/files/nodes/{nodeId}/restore":     1,
	"DELETE /api/v1/projects/{projectId}/files/nodes/{nodeId}/permanent": 1,
	"POST /api/v1/projects/{projectId}/files/uploads/initiate":           1,
	"POST /api/v1/projects/{projectId}/files/uploads/complete":           1,
}

func TestRouteCoverage_FileDocsGates(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		got := 0
		for _, g := range rt.gates {
			if g.resource == resFileDocsArea {
				got++
			}
		}
		if want := fileDocsGates[rt.key()]; got != want {
			t.Errorf("%s: %d docs-area gates, want %d", rt.key(), got, want)
		}
		if _, ok := fileDocsGates[rt.key()]; ok {
			seen[rt.key()] = true
		}
	}
	for k := range fileDocsGates {
		if !seen[k] {
			t.Errorf("%q is not a registered route", k)
		}
	}
}

// Changing what is in a task's folder changes the task's attachments, so every
// project file route that writes also asks for the task.
var fileTaskGates = []string{
	"POST /api/v1/projects/{projectId}/files/folders",
	"PATCH /api/v1/projects/{projectId}/files/nodes/{nodeId}",
	"DELETE /api/v1/projects/{projectId}/files/nodes/{nodeId}",
	"POST /api/v1/projects/{projectId}/files/nodes/{nodeId}/restore",
	"DELETE /api/v1/projects/{projectId}/files/nodes/{nodeId}/permanent",
	"POST /api/v1/projects/{projectId}/files/uploads/initiate",
	"POST /api/v1/projects/{projectId}/files/uploads/complete",
}

func TestRouteCoverage_FileTaskGates(t *testing.T) {
	var got, into []string
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		for _, g := range rt.gates {
			switch g.resource {
			case resFileTask:
				got = append(got, rt.key())
			case resFileIntoTask:
				into = append(into, rt.key())
			}
		}
	}
	want := slices.Clone(fileTaskGates)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("routes with the task gate = %v, want %v", got, want)
	}
	// Only an update brings a file onto a task that was elsewhere before.
	if want := []string{"PATCH /api/v1/projects/{projectId}/files/nodes/{nodeId}"}; !slices.Equal(into, want) {
		t.Errorf("routes that ask for files:read into a task = %v, want %v", into, want)
	}
}

// A project conversation reaches its agent, and a message or retry reaches an
// environment: every by-id conversation route gates on the agent, and those two
// on the environment too (GHSA-q6g7-6rw4-r4ff MED-02).
func TestRouteCoverage_ConversationGates(t *testing.T) {
	const project = "/api/v1/projects/{projectId}/conversations/{conversationId}"
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(&iamUserStore{}))) {
		var got []string
		for _, g := range rt.gates {
			switch g.resource {
			case resConversationAgent, resConversationEnvironment, resRetryEnvironment:
				got = append(got, g.resource)
			}
		}
		var want []string
		if strings.Contains(rt.pattern, project) || strings.Contains(rt.pattern, "/agents/me/conversations/") {
			want = []string{resConversationAgent}
		}
		switch rt.key() {
		case "POST " + project + "/messages":
			want = append(want, resConversationEnvironment)
		case "POST " + project + "/retry":
			want = append(want, resRetryEnvironment)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: conversation gates %v, want %v", rt.key(), got, want)
		}
	}
}
