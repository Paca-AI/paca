// Package router wires global middleware and all route groups onto a chi.Router.
package router

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	roledom "github.com/Paca-AI/api/internal/domain/role"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// Deps holds all handler and middleware dependencies.
type Deps struct {
	TokenManager *jwttoken.Manager
	APIKeyAuth   httpmw.APIKeyAuthenticator
	// IAM decides every route gate (see guards).
	IAM     *iam.Authorizer
	Health  *handler.HealthHandler
	Version *handler.VersionHandler
	Auth    *handler.AuthHandler
	Session *handler.SessionHandler
	User    *handler.UserHandler
	// Role serves the IAM roles and attachments API; RoleAttachments backs the
	// assignment gates (which roles a request adds and removes). Both are
	// optional: without Role the API is not mounted.
	Role *handler.RoleHandler
	// Roles backs the account gates (role assignment and account creation).
	Roles   httpmw.RoleLookup
	Project *handler.ProjectHandler
	Task    *handler.TaskHandler
	// Initiative serves /initiatives and its links; optional.
	Initiative *handler.InitiativeHandler
	// ProjectGroup serves /project-groups; optional.
	ProjectGroup *handler.ProjectGroupHandler
	// GroupRoles backs the gates on the roles somebody holds in project groups.
	GroupRoles httpmw.GroupRoleLookup
	Sprint     *handler.SprintHandler
	View       *handler.ViewHandler
	Attachment *handler.AttachmentHandler
	Document   *handler.DocumentHandler
	DocFile    *handler.DocFileHandler
	// File serves the Drive-style file manager (/files and
	// /projects/{projectId}/files); optional.
	File         *handler.FileHandler
	Notification *handler.NotificationHandler
	Push         *handler.PushHandler
	// NotificationHealth serves the notification delivery health to admins; optional.
	NotificationHealth *handler.NotificationHealthHandler
	APIKey             *handler.APIKeyHandler
	Plugin             *handler.PluginHandler
	PluginOutboundHost *handler.PluginOutboundHostHandler
	Skills             *handler.SkillsHandler
	// PluginAssets streams plugin bundle files out of the plugin store; optional.
	PluginAssets *handler.PluginAssetsHandler
	Agent        *handler.AgentHandler
	// ConfigBundle serves the project configuration-bundle endpoints
	// (export, preview, apply); optional.
	ConfigBundle *handler.ConfigBundleHandler
	// ServiceAccount serves /admin/service-accounts; optional.
	ServiceAccount *handler.ServiceAccountHandler
	// AgentEnvironments / SessionEnvironments back the chat environment
	// gates (guards.ChatEnvironment / SessionEnvironment).
	AgentEnvironments httpmw.AgentEnvironmentLookup
	// AgentScopes tells whether a project agent is global, so the project
	// agent write routes can require workspace-level agents:write for it.
	AgentScopes httpmw.AgentScopeLookup
	// MemberPrincipals resolves the assignees of a task request to principals.
	TaskNumbers httpmw.TaskNumberLookup
	// Conversations resolves a conversation addressed by id alone (the agent
	// API and global chat) to its project or global agent, and ChatSessions a
	// global chat session to its agent, for the conversations gates.
	Conversations httpmw.ConversationLookup
	ChatSessions  httpmw.ChatSessionLookup
	// FileAreas tells which file manager nodes sit in a project's Documentation
	// subtree, so those routes also require the docs action.
	FileAreas httpmw.FileAreaLookup
	// FileTasks tells which file manager nodes are in a task's folder, so that
	// changing those also requires tasks:write on the task.
	FileTasks httpmw.FileTaskLookup
	// DocTrees reads what a documentation folder holds, so that moving,
	// trashing or purging one is authorized on its documents.
	DocTrees         httpmw.DocTreeLookup
	MemberPrincipals httpmw.MemberPrincipalLookup
	// ChangeHeads stamps project reads with the change-log head (X-Change-Seq),
	// so a realtime client can start its feed where its data was read. Optional.
	ChangeHeads         httpmw.ChangeHeadReader
	SessionEnvironments httpmw.SessionEnvironmentLookup
	Environment         *handler.EnvironmentHandler
	// Git serves the linked-repository, credential and webhook endpoints; optional.
	Git          *handler.GitHandler
	Annotation   *handler.AnnotationHandler
	Conversation *handler.ConversationHandler
	Automation   *handler.AutomationHandler
	Settings     *handler.SettingsHandler
	SSO          *handler.SSOHandler
	// MFA serves TOTP enrollment and the admin login-security endpoints; optional.
	MFA             *handler.MFAHandler
	ProjectActivity *handler.ProjectActivityHandler
	ProjectExport   *handler.ProjectExportHandler
	// ProjectImport serves imports from other tools; optional.
	ProjectImport *handler.ProjectImportHandler
	// OAuthMetadata serves the OAuth discovery documents for remote MCP;
	// optional: nil (OAUTH_ENABLED=false) mounts none of the OAuth routes.
	OAuthMetadata *handler.OAuthMetadataHandler
	// OAuthRegister serves Dynamic Client Registration; optional like
	// OAuthMetadata.
	OAuthRegister *handler.OAuthRegisterHandler
	// OAuthAuthorize serves GET /oauth/authorize; optional like
	// OAuthMetadata.
	OAuthAuthorize *handler.OAuthAuthorizeHandler
	// OAuthConsent is the API behind the web consent page; optional like
	// OAuthMetadata.
	OAuthConsent *handler.OAuthConsentHandler
	// OAuthToken serves POST /oauth/token; optional like OAuthMetadata.
	OAuthToken *handler.OAuthTokenHandler
	// OAuthRevoke serves POST /oauth/revoke; optional like OAuthMetadata.
	OAuthRevoke *handler.OAuthRevokeHandler
	// OAuthConnectors serves the signed-in user's connector list and revoke
	// (/api/v1/users/me/oauth-connectors); optional like OAuthMetadata.
	OAuthConnectors *handler.OAuthConnectorHandler
	Log             *slog.Logger
	// CORSAllowedOrigins is the CORS allow-list — see corsMiddleware. A nil
	// or empty slice (the zero value) allows no other origin.
	CORSAllowedOrigins []string
	// AuthRateLimit caps requests per minute per client IP on each public
	// credential endpoint under /auth; refresh gets 3x. 0 (the zero value)
	// disables the limits.
	AuthRateLimit int
}

// New builds and returns a configured http.Handler.
func New(deps Deps) http.Handler {
	r := chi.NewRouter()

	// require builds the permission gate each route declares — see guards.
	require := newGuards(deps)

	// Global middleware
	r.Use(requestIDMiddleware())
	r.Use(loggerMiddleware(deps.Log))
	r.Use(chimw.Recoverer)
	r.Use(corsMiddleware(deps.CORSAllowedOrigins))
	// Lets a sign-in or refresh record where it came from (see domainauth.ClientInfo).
	r.Use(httpmw.WithClientInfo)

	// Per-client-IP rate limits for public auth endpoints; each call builds
	// its own budget.
	authLimitWith := func(perMinute int, onLimited http.Handler) func(http.Handler) http.Handler {
		if perMinute <= 0 {
			return func(next http.Handler) http.Handler { return next }
		}
		return httpmw.RateLimit(perMinute, time.Minute, onLimited)
	}
	authLimit := func(perMinute int) func(http.Handler) http.Handler {
		return authLimitWith(perMinute, nil)
	}

	// OAuth discovery for remote MCP clients — public, at the root because
	// RFC 9728 and RFC 8414 fix the well-known paths. The protected-resource
	// document is also served path-suffixed for the /mcp resource, the first
	// URL MCP clients try.
	if deps.OAuthMetadata != nil {
		r.Get("/.well-known/oauth-protected-resource", deps.OAuthMetadata.ProtectedResource)
		r.Get("/.well-known/oauth-protected-resource/mcp", deps.OAuthMetadata.ProtectedResource)
		r.Get("/.well-known/oauth-authorization-server", deps.OAuthMetadata.AuthorizationServer)
	}
	// OAuth protocol endpoints live under /oauth/ (one gateway prefix).
	// Registration is public (RFC 7591), so it is rate-limited like login.
	if deps.OAuthRegister != nil {
		r.With(authLimit(deps.AuthRateLimit)).Post("/oauth/register", deps.OAuthRegister.Register)
	}
	// Public too: a browser arrives here from the MCP client, with or
	// without a session. It validates, then redirects to the web consent page.
	if deps.OAuthAuthorize != nil {
		r.With(authLimit(deps.AuthRateLimit)).Get("/oauth/authorize", deps.OAuthAuthorize.Authorize)
	}
	// Public: the client proves itself with its secret (confidential) or the
	// PKCE verifier (public), not a user session. Refreshes are routine, so
	// the budget is 3x, like /auth/refresh.
	if deps.OAuthToken != nil {
		r.With(authLimit(3*deps.AuthRateLimit)).Post("/oauth/token", deps.OAuthToken.Token)
	}
	// Public as well (RFC 7009): the client authenticates like at /token.
	if deps.OAuthRevoke != nil {
		r.With(authLimit(3*deps.AuthRateLimit)).Post("/oauth/revoke", deps.OAuthRevoke.Revoke)
	}

	r.Route("/api", func(r chi.Router) {
		// Public routes
		r.Get("/healthz", deps.Health.Check)

		r.Route("/v1", func(r chi.Router) {
			// Version / update check — public, no auth required.
			if deps.Version != nil {
				r.Get("/version", deps.Version.Check)
				r.Get("/releases", deps.Version.ListReleases)
			}

			// Workspace branding — public, no auth required. Read pre-login
			// (login page) and on every page load, so it can't sit behind
			// the Authn middleware the way /admin/settings' writes do below.
			if deps.Settings != nil {
				r.Get("/branding", deps.Settings.GetBranding)
			}

			// Environment deployment config (subdomain base / SSH bastion
			// host) — public, no auth required, same "read on every
			// relevant page load" shape as /branding above. Not
			// project-scoped (unlike every other /environments route
			// below): both values are a single deployment-wide setting,
			// not something that varies per project.
			if deps.Environment != nil {
				r.Get("/environments/config", deps.Environment.GetConfig)
			}

			// Auth. Every public endpoint here is rate-limited per client IP
			// (password guessing, token-set brute force, and SSO login
			// filling Redis with sign-in attempts). Each endpoint has its own
			// budget so refreshes can't starve logins (see authLimit above).
			r.Route("/auth", func(r chi.Router) {
				r.With(authLimit(deps.AuthRateLimit)).Post("/login", deps.Auth.Login)
				r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/verify", deps.Auth.VerifyMFA)
				r.With(authLimit(3*deps.AuthRateLimit)).Post("/refresh", deps.Auth.Refresh)
				r.With(authLimit(3*deps.AuthRateLimit)).Post("/annotation-refresh", deps.Auth.AnnotationRefresh)
				r.With(httpmw.Authn(deps.TokenManager)).Post("/logout", deps.Auth.Logout)
				if deps.MFA != nil {
					// Public — the login page asks whether to offer the
					// password form (off in SSO-only mode) before sign-in.
					r.Get("/login-options", deps.MFA.LoginOptions)
					// Enrollment for an account that policy requires to use MFA
					// but that cannot sign in until it has; password-authenticated.
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/passkey/options", deps.Auth.PasskeyOptions)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/passkey/verify", deps.Auth.PasskeyVerify)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup", deps.MFA.SetupBegin)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/confirm", deps.MFA.SetupConfirm)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/passkey/options", deps.MFA.SetupPasskeyBegin)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/passkey/finish", deps.MFA.SetupPasskeyFinish)
				}
				// Public — the link a password-set-token email points to;
				// the token itself (not a session) proves the caller's right
				// to act on the account.
				r.With(authLimit(deps.AuthRateLimit)).Post("/password/set", deps.User.SetPassword)

				// SSO / OIDC sign-in — public: the login page lists the
				// enabled providers, and login/callback are top-level
				// browser navigations to and back from the provider.
				if deps.SSO != nil {
					r.Get("/sso/providers", deps.SSO.ListPublicProviders)
					// Browser navigations: over the limit, back to the login
					// page with an error rather than a bare JSON 429.
					ssoLimited := http.HandlerFunc(deps.SSO.RateLimited)
					r.With(authLimitWith(deps.AuthRateLimit, ssoLimited)).Get("/sso/{slug}/login", deps.SSO.Login)
					r.With(authLimitWith(deps.AuthRateLimit, ssoLimited)).Get("/sso/{slug}/callback", deps.SSO.Callback)
				}
			})

			// OAuth consent for remote MCP: what the web consent page reads
			// and posts. A human's own web session only (RequireJWTAuth
			// refuses API keys and OAuth tokens).
			if deps.OAuthConsent != nil {
				r.Route("/oauth", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireJWTAuth())
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/consent", deps.OAuthConsent.Show)
					r.Post("/consent", deps.OAuthConsent.Decide)
				})
			}

			// Users
			r.Route("/users", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				// Password change allowed even with MustChangePassword=true.
				r.With(httpmw.RequireJWTAuth()).Patch("/me/password", deps.User.ChangeMyPassword)

				// All other self-service routes require a fresh password.
				r.Group(func(r chi.Router) {
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/me", deps.User.GetMe)
					r.Patch("/me", deps.User.UpdateMe)
					r.Get("/me/global-permissions", deps.User.GetMyGlobalPermissions)
					r.Get("/me/project-shortlist", deps.Project.GetMyProjectShortlist)
					if deps.MFA != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/mfa", deps.MFA.Status)
							r.Post("/me/mfa/enroll", deps.MFA.Begin)
							r.Post("/me/mfa/confirm", deps.MFA.Confirm)
							r.Post("/me/mfa/disable", deps.MFA.Disable)
							r.Post("/me/mfa/recovery-codes", deps.MFA.RegenerateRecoveryCodes)
							r.Get("/me/passkeys", deps.MFA.ListPasskeys)
							r.Post("/me/passkeys/register/options", deps.MFA.BeginPasskeyRegistration)
							r.Post("/me/passkeys/register/finish", deps.MFA.FinishPasskeyRegistration)
							r.Post("/me/passkeys/verify/options", deps.MFA.BeginPasskeyVerification)
							r.Delete("/me/passkeys/{passkeyId}", deps.MFA.DeletePasskey)
						})
					}
					// Signed-in devices — JWT/cookie auth only, so a leaked API key
					// can neither list nor end the owner's sessions.
					if deps.Session != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/sessions", deps.Session.List)
							r.Delete("/me/sessions", deps.Session.RevokeOthers)
							r.Delete("/me/sessions/{sessionId}", deps.Session.Revoke)
						})
					}
					// Connectors (remote MCP): a human's own web session only,
					// so an API key or an OAuth token can neither list nor
					// revoke them.
					if deps.OAuthConnectors != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/oauth-connectors", deps.OAuthConnectors.List)
							r.Delete("/me/oauth-connectors/{clientId}", deps.OAuthConnectors.Revoke)
						})
					}
					r.Post("/me/avatar/initiate-upload", deps.User.InitiateAvatarUpload)
					r.Post("/me/avatar/complete-upload", deps.User.CompleteAvatarUpload)
					r.Delete("/me/avatar", deps.User.DeleteAvatar)

					// Cross-project "assigned to me" tasks — home page widget.
					if deps.Task != nil {
						r.Get("/me/tasks", deps.Task.ListAssignedToMe)
						r.Get("/me/waiting-tasks", deps.Task.ListWaitingTasks)
					}

					// API key management — JWT/cookie auth only.
					if deps.APIKey != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/api-keys", deps.APIKey.List)
							r.Post("/me/api-keys", deps.APIKey.Create)
							r.Delete("/me/api-keys/{keyId}", deps.APIKey.Revoke)
						})
					}

					// Notification routes
					if deps.Notification != nil {
						r.Get("/me/notifications", deps.Notification.List)
						r.Patch("/me/notifications/{notificationId}/read", deps.Notification.MarkAsRead)
						r.Post("/me/notifications/read-all", deps.Notification.MarkAllAsRead)
					}

					// Web Push and push preferences: the caller's own, JWT/cookie auth.
					if deps.Push != nil {
						r.Get("/me/push", deps.Push.Settings)
						r.Post("/me/push/subscriptions", deps.Push.Subscribe)
						r.Post("/me/push/subscriptions/delete", deps.Push.Unsubscribe)
						r.Put("/me/push/preferences", deps.Push.SetPreference)
						r.Put("/me/push/do-not-disturb", deps.Push.SetDoNotDisturb)
					}
				})
			})

			// Admin
			r.Route("/admin", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireFreshPassword())

				// User management. Create/update edit the profile only: a user's
				// roles are a privilege of their own (roles:assign) and are
				// changed solely by PUT /users/{userId}/roles below.
				r.With(require.Global(iam.ActionUsersRead)).Get("/users", deps.User.ListUsers)
				r.With(require.Global(iam.ActionUsersRead)).Get("/users/cursor", deps.User.ListUsersByCursor)
				r.With(require.Global(iam.ActionUsersWrite), require.GrantDefaultRole()).Post("/users", deps.User.CreateUser)
				r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionUsersRead)).Get("/users/{userId}", deps.User.GetUserByID)
				r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionUsersWrite), require.ControlForEmail("userId")).Patch("/users/{userId}", deps.User.AdminUpdateUser)
				r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionUsersWrite), require.Control("userId")).Patch("/users/{userId}/password", deps.User.ResetPassword)
				r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionUsersDelete)).Delete("/users/{userId}", deps.User.DeleteUser)

				// IAM roles and attachments (platform roles, project_id NULL).
				// Reads and writes are gated on the role named in the URL
				// ("role/{roleId}"; collection routes on "role/*"). Saving a
				// policy, or making a role the default, needs only roles:write:
				// it is root-equivalent, and nothing compares the policy with
				// what the caller holds. Attachments are replace-sets (a user's
				// platform-wide roles, and a global agent's) gated like
				// iam:PassRole: roles:assign on role/{roleId} of each role the
				// request adds or removes; what the assigner holds is not asked.
				if deps.Role != nil {
					r.With(require.Global(iam.ActionRolesRead)).Get("/roles", deps.Role.List)
					r.With(require.Global(iam.ActionRolesWrite)).Post("/roles", deps.Role.Create)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesRead)).Get("/roles/{roleId}", deps.Role.Get)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Put("/roles/{roleId}", deps.Role.Update)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Delete("/roles/{roleId}", deps.Role.Delete)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Put("/roles/{roleId}/default", deps.Role.SetDefault)

					r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionRolesRead)).Get("/users/{userId}/roles", deps.Role.ListAccountRoles(roledom.AccountUser, "userId"))
					r.With(require.AssignRoles("userId")).Put("/users/{userId}/roles", deps.Role.ReplaceAccountRoles(roledom.AccountUser, "userId"))

					r.With(require.ServiceAccount(iam.ActionRolesRead, iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}/roles", deps.Role.ListAccountRoles(roledom.AccountServiceAccount, "serviceAccountId"))
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite), require.AssignRoles("serviceAccountId")).Put("/service-accounts/{serviceAccountId}/roles", deps.Role.ReplaceAccountRoles(roledom.AccountServiceAccount, "serviceAccountId"))

					r.With(require.GlobalAgentRoles(iam.ActionRolesRead, iam.ActionAgentsRead)).Get("/agents/{agentId}/roles", deps.Role.ListAccountRoles(roledom.AccountAgent, "agentId"))
					r.With(require.GlobalAgentRoles(iam.ActionAgentsWrite), require.AssignRoles("agentId")).Put("/agents/{agentId}/roles", deps.Role.ReplaceAccountRoles(roledom.AccountAgent, "agentId"))
				}

				// Service accounts: workspace-level non-human accounts with their own
				// API keys and roles (roles are served with the role routes above).
				// Minting or revoking a key needs a signed-in session, never another
				// API key, so a leaked key cannot create more credentials.
				if deps.ServiceAccount != nil {
					sa := deps.ServiceAccount
					r.With(require.Global(iam.ActionServiceAccountsRead)).Get("/service-accounts", sa.List)
					r.With(require.Global(iam.ActionServiceAccountsWrite)).Post("/service-accounts", sa.Create)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}", sa.Get)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Patch("/service-accounts/{serviceAccountId}", sa.Update)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}", sa.Delete)

					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Post("/service-accounts/{serviceAccountId}/avatar/initiate-upload", sa.InitiateAvatarUpload)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Post("/service-accounts/{serviceAccountId}/avatar/complete-upload", sa.CompleteAvatarUpload)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}/avatar", sa.DeleteAvatar)

					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}/api-keys", sa.ListAPIKeys)
					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsWrite), require.Control("serviceAccountId")).Post("/service-accounts/{serviceAccountId}/api-keys", sa.CreateAPIKey)
					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}/api-keys/{keyId}", sa.RevokeAPIKey)
				}

				// Global agent management — CRUD for AgentScopeGlobal agents,
				// mirroring the user/global-role shape above. Global agents are
				// not tied to any project; they're attached to one later via the
				// same "invite a member" flow used for humans (POST
				// /projects/{projectId}/members with agent_id set — see below).
				if deps.Agent != nil {
					// A route that names one agent is authorized on "agent/{agentId}",
					// so a Deny on it, or a role limited to some agents, applies.
					agentRead := require.PlatformEntity("agent", "agentId", resGlobalAgent, iam.ActionAgentsRead)
					agentWrite := require.PlatformEntity("agent", "agentId", resGlobalAgent, iam.ActionAgentsWrite)

					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents", deps.Agent.ListGlobalAgents)
					r.With(require.Global(iam.ActionAgentsWrite), require.GrantDefaultRole()).Post("/agents", deps.Agent.CreateGlobalAgent)
					r.With(agentRead).Get("/agents/{agentId}", deps.Agent.GetGlobalAgent)
					// Whoever edits an agent controls what it does, so every edit asks for
					// control, a new name as well as a new allow-list.
					r.With(agentWrite, require.Control("agentId")).Patch("/agents/{agentId}", deps.Agent.UpdateGlobalAgent)
					r.With(agentWrite).Delete("/agents/{agentId}", deps.Agent.DeleteGlobalAgent)

					// An agent's roles are replaced through PUT /agents/{agentId}/roles
					// (roles:assign on top of agents:write), registered with the role routes.

					// ACP local bridge
					r.With(httpmw.RequireJWTAuth(), agentWrite, require.Control("agentId")).Post("/agents/{agentId}/acp-bridge-token", deps.Agent.GenerateGlobalACPBridgeToken)
					r.With(agentRead).Get("/agents/{agentId}/acp-bridge-status", deps.Agent.GetGlobalACPBridgeStatus)
					r.With(httpmw.RequireJWTAuth(), agentWrite, require.Control("agentId")).Post("/agents/{agentId}/mcp-agent-key", deps.Agent.GenerateGlobalAgentMCPKey)
					// Approving `paca agent login` hands out the same access as
					// the two credentials above, so it has the same gates.
					if deps.OAuthConsent != nil {
						r.With(httpmw.RequireJWTAuth(), agentWrite, require.Control("agentId")).Get("/agents/{agentId}/oauth-consent", deps.OAuthConsent.ShowAgent)
						r.With(httpmw.RequireJWTAuth(), agentWrite, require.Control("agentId")).Post("/agents/{agentId}/oauth-consent", deps.OAuthConsent.DecideAgent)
					}

					// Avatar
					r.With(agentWrite).Post("/agents/{agentId}/avatar/initiate-upload", deps.Agent.InitiateGlobalAvatarUpload)
					r.With(agentWrite).Post("/agents/{agentId}/avatar/complete-upload", deps.Agent.CompleteGlobalAvatarUpload)
					r.With(agentWrite).Delete("/agents/{agentId}/avatar", deps.Agent.DeleteGlobalAvatar)

					// MCP servers
					r.With(agentRead).Get("/agents/{agentId}/mcp-servers", deps.Agent.ListGlobalAgentMCPServers)
					r.With(agentWrite, require.Control("agentId")).Post("/agents/{agentId}/mcp-servers", deps.Agent.AddGlobalAgentMCPServer)
					r.With(agentWrite, require.Control("agentId")).Patch("/agents/{agentId}/mcp-servers/{serverId}", deps.Agent.UpdateGlobalAgentMCPServer)
					r.With(agentWrite, require.Control("agentId")).Delete("/agents/{agentId}/mcp-servers/{serverId}", deps.Agent.DeleteGlobalAgentMCPServer)

					// Skills
					r.With(agentRead).Get("/agents/{agentId}/skills", deps.Agent.ListGlobalAgentSkills)
					r.With(agentWrite, require.Control("agentId")).Post("/agents/{agentId}/skills", deps.Agent.AddGlobalAgentSkill)
					r.With(agentWrite, require.Control("agentId")).Patch("/agents/{agentId}/skills/{skillId}", deps.Agent.UpdateGlobalAgentSkill)
					r.With(agentWrite, require.Control("agentId")).Delete("/agents/{agentId}/skills/{skillId}", deps.Agent.DeleteGlobalAgentSkill)

					// Environment variables
					r.With(agentRead).Get("/agents/{agentId}/env-vars", deps.Agent.ListGlobalAgentEnvVars)
					r.With(agentWrite, require.Control("agentId")).Post("/agents/{agentId}/env-vars", deps.Agent.AddGlobalAgentEnvVar)
					r.With(agentWrite, require.Control("agentId")).Patch("/agents/{agentId}/env-vars/{envVarId}", deps.Agent.UpdateGlobalAgentEnvVar)
					r.With(agentWrite, require.Control("agentId")).Delete("/agents/{agentId}/env-vars/{envVarId}", deps.Agent.DeleteGlobalAgentEnvVar)

					// Hooks
					r.With(agentRead).Get("/agents/{agentId}/hooks", deps.Agent.ListGlobalAgentHooks)
					r.With(agentWrite, require.Control("agentId")).Post("/agents/{agentId}/hooks", deps.Agent.AddGlobalAgentHook)
					r.With(agentWrite, require.Control("agentId")).Patch("/agents/{agentId}/hooks/{hookId}", deps.Agent.UpdateGlobalAgentHook)
					r.With(agentWrite, require.Control("agentId")).Delete("/agents/{agentId}/hooks/{hookId}", deps.Agent.DeleteGlobalAgentHook)
				}

				// Workspace branding (logo/favicon/primary color) — a
				// singleton, so no {id} in the path. Sub-routed under
				// "/settings/logo" and "/settings/favicon" with an "/avatar/…"
				// suffix so the frontend can drive both through the same
				// generic avatar-upload client/component used for
				// users/agents/projects (which always POSTs/DELETEs to
				// "{basePath}/avatar/…").
				// Notification delivery health: operational diagnostics, so held to the
				// same bar as changing instance settings.
				if deps.NotificationHealth != nil {
					r.With(require.Global(iam.ActionSettingsWrite)).Get("/notifications/health", deps.NotificationHealth.Get)
				}

				if deps.Settings != nil {
					write := require.Global(iam.ActionSettingsWrite)
					r.With(write).Patch("/settings", deps.Settings.UpdateSettings)
					r.With(write).Get("/settings/oauth-redirect-uri-allowlist", deps.Settings.GetOAuthRedirectAllowlist)
					r.With(write).Put("/settings/oauth-redirect-uri-allowlist", deps.Settings.UpdateOAuthRedirectAllowlist)
					r.With(write).Delete("/settings/oauth-redirect-uri-allowlist", deps.Settings.ResetOAuthRedirectAllowlist)
					r.With(write).Post("/settings/logo/avatar/initiate-upload", deps.Settings.InitiateLogoUpload)
					r.With(write).Post("/settings/logo/avatar/complete-upload", deps.Settings.CompleteLogoUpload)
					r.With(write).Delete("/settings/logo/avatar", deps.Settings.DeleteLogo)
					r.With(write).Post("/settings/favicon/avatar/initiate-upload", deps.Settings.InitiateFaviconUpload)
					r.With(write).Post("/settings/favicon/avatar/complete-upload", deps.Settings.CompleteFaviconUpload)
					r.With(write).Delete("/settings/favicon/avatar", deps.Settings.DeleteFavicon)
				}

				// Login security: MFA requirement, IP allow-lists, and resetting
				// an account's MFA. Root-equivalent — see
				// iam.ActionSettingsSecurityWrite.
				if deps.MFA != nil {
					sec := require.Global(iam.ActionSettingsSecurityWrite)
					r.With(sec).Get("/auth-security", deps.MFA.GetPolicy)
					r.With(sec).Put("/auth-security", deps.MFA.PutPolicy)
					r.With(sec).Get("/users/{userId}/allowed-cidrs", deps.MFA.GetUserCIDRs)
					r.With(sec).Put("/users/{userId}/allowed-cidrs", deps.MFA.PutUserCIDRs)
					r.With(sec).Delete("/users/{userId}/mfa", deps.MFA.ResetUserMFA)
				}

				// SSO / OIDC identity providers. A separate permission from
				// settings:write — see iam.ActionSettingsSSOWrite for
				// why it is root-equivalent. Reads are gated by it too: the
				// list carries each provider's full configuration.
				if deps.SSO != nil {
					sso := require.Global(iam.ActionSettingsSSOWrite)
					r.With(sso).Get("/sso/providers", deps.SSO.ListProviders)
					r.With(sso).Post("/sso/providers", deps.SSO.CreateProvider)
					r.With(sso).Put("/sso/providers/{providerId}", deps.SSO.UpdateProvider)
					r.With(sso).Delete("/sso/providers/{providerId}", deps.SSO.DeleteProvider)
				}
			})

			// IAM role editor helpers — pure functions over the action registry and
			// the attribute schema (no workspace data is read), so any
			// authenticated caller may use them. The one exception is a
			// simulation that names a principal: that exposes the
			// principal's grants and needs roles:read on role/*.
			if deps.Role != nil {
				r.Route("/roles", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/actions", deps.Role.Actions)
					r.Get("/attribute-schema", deps.Role.AttributeSchema)
					r.Post("/validate", deps.Role.Validate)
					r.With(require.SimulateWithPrincipal()).Post("/simulate", deps.Role.Simulate)
				})
			}

			// Projects — collection routes.
			// Registered via r.Group (not r.Route) so these stay in the same
			// routing tree as the "/projects/{projectId}" mount below — chi
			// treats two separate Route()/Mount() calls sharing the "projects"
			// prefix as competing mounts, and the {projectId} one wins even for
			// paths like /projects/workspace-stats, shadowing the static route.
			r.Group(func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireFreshPassword())
				r.Get("/projects", deps.Project.ListProjects)
				r.Get("/projects/workspace-stats", deps.Project.GetWorkspaceStats)
				r.Get("/projects/workspace-trend", deps.Project.GetWorkspaceTrend)
				// Workspace-wide search; results are scoped in the handler.
				r.Get("/search", deps.Project.Search)
				r.With(require.ProjectCreate()).Post("/projects", deps.Project.CreateProject)
				// Imports from other tools. Each one creates a project without a
				// group, so it needs projects:create on the project collection
				// as well as projects:import.
				if deps.ProjectImport != nil {
					r.Route("/imports/jira", func(r chi.Router) {
						r.Use(require.Global(iam.ActionProjectsCreate), require.Global(iam.ActionProjectsImport))
						r.Post("/preview", deps.ProjectImport.PreviewJira)
						r.Post("/", deps.ProjectImport.StartJira)
					})
				}
				if deps.Task != nil {
					r.With(require.TaskByKey(iam.ActionTasksRead)).Get("/tasks/by-key/{taskKey}", deps.Task.GetTaskByKey)
				}
				// Files (general scope): the workspace's own files. The roots route
				// lists the general folder and every project whose files the caller
				// may read, and filters in the handler (see openRouteGroups).
				if deps.File != nil {
					r.Route("/files", func(r chi.Router) {
						r.Get("/roots", deps.File.Roots)
						mountFileRoutes(r, deps.File, require.Global(iam.ActionFilesRead), require.Global(iam.ActionFilesWrite), nil, nil, nil, nil)
					})
				}
			})

			// Initiatives: workspace-level outcomes linking work from several
			// projects. Their own actions are checked here; the linked work is
			// filtered per project inside the handler.
			if deps.Initiative != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					mountInitiativeRoutes(r, require, deps.Initiative)
				})
			}

			// Project groups: names that keep projects together. Which groups the
			// list holds is decided in the handler (see openRouteGroups).
			if deps.ProjectGroup != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/project-groups", deps.ProjectGroup.List)
					r.With(require.Global(iam.ActionProjectGroupsWrite)).Post("/project-groups", deps.ProjectGroup.Create)
					r.With(require.ProjectGroup(iam.ActionProjectGroupsWrite)).Patch("/project-groups/{groupId}", deps.ProjectGroup.Rename)
					r.With(require.ProjectGroup(iam.ActionProjectGroupsWrite)).Delete("/project-groups/{groupId}", deps.ProjectGroup.Delete)
					r.With(require.ProjectGroup(iam.ActionProjectGroupsRead)).Get("/project-groups/{groupId}/members", deps.ProjectGroup.ListMembers)
					r.With(require.ProjectGroup(iam.ActionProjectGroupsWrite, iam.ActionProjectGroupsRead), require.AssignGroupMemberRoles()).
						Put("/project-groups/{groupId}/members/{accountId}", deps.ProjectGroup.SetMember)
				})
			}

			// Port forward resolution — how the Paca browser extension
			// turns "I'm on host:<port>" into "this is environment X in
			// project Y" before it knows which project-scoped endpoint to
			// call next. Not project-scoped in the URL (the caller doesn't
			// know the project yet); scoped instead to the caller's own
			// accessible projects inside the handler itself (see
			// AnnotationRepository.ResolvePortForward).
			if deps.Annotation != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Get("/port-forwards/resolve", deps.Annotation.ResolvePortForward)
				})
			}

			// LLM models, the global agents to pick from, and global chat.
			// Every route needs a signed-in caller (human or agent-API-key);
			// chatting also needs conversations:read / conversations:write on
			// the agent. Static children
			// ("llm-models", "skill-templates", "me", "chat-sessions",
			// "conversations") are matched before the "{agentId}" wildcard
			// branch — chi, like any radix-tree router, always prefers a
			// literal path segment over a param at the same level, the same
			// way "/projects/workspace-stats" is disambiguated from
			// "/projects/{projectId}" elsewhere in this file.
			if deps.Agent != nil {
				r.Route("/agents", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/llm-models", deps.Agent.GetLLMModels)
					r.Get("/skill-templates", deps.Agent.ListSkillTemplates)

					// The global agents to pick from, open to any signed-in
					// caller — also one who may not chat with them: the
					// project "add member" dialog lists them here too
					// (chattable=true leaves out the agents they may not chat
					// with). So it has its own handler returning only what
					// picking an agent needs. Never mount the admin listing here:
					// an agent's configuration and roles need agents:read.
					r.Get("/", deps.Agent.ListChattableAgents)

					// Agent self-service (authenticated with the agent's
					// own API key) — what the MCP server calls when running as a
					// global agent to populate its own permission map.
					r.Get("/me/global-permissions", deps.Agent.GetMyGlobalPermissions)
					r.Get("/me/projects", deps.Agent.GetMyInvitedProjects)
					// Who the calling agent is, and (only for one signed in
					// with `paca agent login`) a ticket to connect its bridge.
					r.Get("/me", deps.Agent.GetMe)
					r.With(httpmw.RequireAgentSignIn()).Post("/me/bridge-ticket", deps.Agent.BridgeTicket)

					// Agent self-service reads of a conversation by ID (any
					// project, or global) — the read_conversation MCP tool's
					// path when a user attaches a Conversation as chat context.
					// Deliberately separate from the human-facing
					// /projects/{projectId}/conversations and
					// /agents/conversations routes below: both of those
					// authorize against a human member/actor identity a bare
					// agent doesn't have (see
					// agentdom.Service.GetConversationForAgent's doc comment).
					if deps.Conversation != nil {
						r.With(require.ConversationByID("conversationId", iam.ActionConversationsRead), require.ConversationAgent(iam.ActionConversationsRead)).Get("/me/conversations/{conversationId}", deps.Conversation.GetConversationForAgent)
						r.With(require.ConversationByID("conversationId", iam.ActionConversationsRead), require.ConversationAgent(iam.ActionConversationsRead)).Get("/me/conversations/{conversationId}/events", deps.Conversation.GetConversationEventsForAgent)
					}

					// Global chat — chatting with a global agent from the home
					// page / admin pages, no project context. Reading needs
					// conversations:read and chatting conversations:write, on
					// the agent ("agent/<id>"); the built-in USER role holds
					// both on every global agent. The gates decide which agents
					// a caller may chat with; the services still limit every
					// session and conversation to the caller's own.
					//
					// The two collection routes need the action on "agent/*",
					// and the handler narrows the result to the agents it is
					// allowed on.
					r.With(require.Global(iam.ActionConversationsWrite)).Post("/resolve-auto", deps.Agent.ResolveGlobalAutoAgent)
					r.With(require.PlatformEntity("agent", "agentId", resGlobalAgent, iam.ActionConversationsRead)).Get("/{agentId}/chat-sessions", deps.Agent.ListGlobalChatSessions)
					r.With(require.PlatformEntity("agent", "agentId", resGlobalAgent, iam.ActionConversationsWrite)).Post("/{agentId}/chat-sessions", deps.Agent.StartGlobalChatSession)
					r.With(require.GlobalChatSession("sessionId", iam.ActionConversationsWrite)).Post("/chat-sessions/{sessionId}/messages", deps.Agent.SendGlobalChatMessage)

					if deps.Conversation != nil {
						readConversation := require.ConversationByID("conversationId", iam.ActionConversationsRead)
						writeConversation := require.ConversationByID("conversationId", iam.ActionConversationsWrite)
						r.With(require.Global(iam.ActionConversationsRead)).Get("/conversations", deps.Conversation.ListGlobalConversations)
						r.With(readConversation).Get("/conversations/{conversationId}", deps.Conversation.GetGlobalConversation)
						r.With(readConversation).Get("/conversations/{conversationId}/events", deps.Conversation.GetGlobalConversationEvents)
						r.With(writeConversation).Post("/conversations/{conversationId}/stop", deps.Conversation.StopGlobalConversation)
						r.With(writeConversation).Post("/conversations/{conversationId}/pause", deps.Conversation.PauseGlobalConversation)
						// Session only, see the project route.
						r.With(httpmw.RequireJWTAuth(), writeConversation).Post("/conversations/{conversationId}/permission-requests/{requestId}/answer", deps.Conversation.AnswerGlobalPermissionRequest)
						r.With(readConversation).Post("/conversations/{conversationId}/heartbeat", deps.Conversation.GlobalConversationHeartbeat)
						r.With(writeConversation).Post("/conversations/{conversationId}/messages", deps.Conversation.SendGlobalConversationMessage)
						r.With(writeConversation).Patch("/conversations/{conversationId}", deps.Conversation.UpdateGlobalConversation)
						r.With(writeConversation).Delete("/conversations/{conversationId}", deps.Conversation.DeleteGlobalConversation)
					}
				})
			}

			// Single-project routes.
			r.Route("/projects/{projectId}", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireFreshPassword())
				r.Use(httpmw.ChangeHead(deps.ChangeHeads))

				// Git: repositories linked through a provider plugin. A credential
				// is minted per use (read and write are separate routes so each
				// declares exactly the action it needs).
				if deps.Git != nil {
					r.With(require.Project(iam.ActionGitRead)).Get("/git/providers", deps.Git.ListProviders)
					// Connections: the credentials (GitHub Apps, access tokens) the
					// project links repositories through. Listing shows the workspace's
					// and the project's own. Creating or deleting a project's own
					// needs git:write and the project-level git.connections:manage;
					// workspace-wide ones are managed under /git/identities with the
					// workspace-level git.identities:manage.
					r.With(require.Project(iam.ActionGitRead)).Get("/git/connections", deps.Git.ListConnections)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Post("/git/connections/setup", deps.Git.BeginProjectSetup)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Post("/git/connections/setup/complete", deps.Git.CompleteProjectSetup)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Delete("/git/connections/{identityId}", deps.Git.DeleteProjectConnection)
					// The repositories a connection sees on the platform, for the
					// link form's picker. It asks the platform with the connection's
					// credential, so it is as gated as linking: git:write.
					r.With(require.Project(iam.ActionGitWrite)).Get("/git/connections/{identityId}/repositories", deps.Git.ListAvailableRepositories)
					// Granting the shared identity access to the owner of a
					// repository this project wants to link (GitHub: installing
					// the App there). The platform decides who may grant; here it
					// takes the same git:write that linking does.
					r.With(require.Project(iam.ActionGitWrite)).Post("/git/access/begin", deps.Git.BeginAccess)
					r.With(require.Project(iam.ActionGitWrite)).Post("/git/access/complete", deps.Git.CompleteAccess)
					// Workflow policy: who may start agent runs, the default responder,
					// the pause switch; and the runs events started.
					r.With(require.Project(iam.ActionGitRead)).Get("/git/settings", deps.Git.GetSettings)
					r.With(require.Project(iam.ActionGitWrite)).Put("/git/settings", deps.Git.PutSettings)
					r.With(require.Project(iam.ActionGitRead)).Get("/git/runs", deps.Git.ListProjectRuns)
					r.Route("/git/repositories", func(r chi.Router) {
						r.With(require.Project(iam.ActionGitRead)).Get("/", deps.Git.ListRepositories)
						// Linking goes through a connection the project can use: a
						// workspace-wide one was made available to every project by
						// whoever holds git.identities:manage, a project's own is its
						// own. git:write is therefore enough.
						r.With(require.Project(iam.ActionGitWrite)).Post("/", deps.Git.LinkRepository)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/webhook", deps.Git.RegisterWebhook)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/reconnect", deps.Git.ReconnectRepository)
						r.With(require.Project(iam.ActionGitRead)).Post("/{repositoryId}/credential/read", deps.Git.ReadCredential)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/credential/write", deps.Git.WriteCredential)

						// Day-to-day work on a linked repository: review, comment,
						// issue and CI. Reads need git:read, writes git:write;
						// approving and merging have their own actions so a role can
						// comment and request changes without satisfying a required
						// review or landing code.
						r.Route("/{repositoryId}", func(r chi.Router) {
							read := require.Project(iam.ActionGitRead)
							write := require.Project(iam.ActionGitWrite)
							// Unlinking lives here, not beside the other /{repositoryId}
							// routes above: mounting this router at "/{repositoryId}" would
							// replace a Delete registered on the same pattern.
							r.With(write).Delete("/", deps.Git.UnlinkRepository)
							r.With(write).Patch("/", deps.Git.UpdateRepository)
							r.With(read).Get("/change-requests/{number}", deps.Git.GetChangeRequest)
							r.With(read).Get("/change-requests/{number}/files", deps.Git.ListChangedFiles)
							r.With(read).Get("/change-requests/{number}/diff", deps.Git.GetDiff)
							r.With(read).Get("/change-requests/{number}/threads", deps.Git.ListThreads)
							r.With(read).Get("/change-requests/{number}/reviews", deps.Git.ListReviews)
							r.With(read).Get("/subjects/{kind}/{number}/comments", deps.Git.ListComments)
							r.With(read).Get("/issues", deps.Git.ListIssues)
							r.With(read).Get("/issues/{number}", deps.Git.GetIssue)
							r.With(read).Get("/checks", deps.Git.GetChecks)
							r.With(read).Get("/checks/{checkId}/logs", deps.Git.GetCheckLogs)
							r.With(read).Get("/files", deps.Git.GetFile)
							r.With(read).Get("/code-search", deps.Git.SearchCode)

							r.With(write).Post("/change-requests", deps.Git.OpenChangeRequest)
							r.With(write).Patch("/change-requests/{number}", deps.Git.UpdateChangeRequest)
							r.With(write).Post("/change-requests/{number}/reviews", deps.Git.SubmitReview)
							r.With(require.Project(iam.ActionGitApprove)).Post("/change-requests/{number}/approvals", deps.Git.ApproveChangeRequest)
							r.With(require.Project(iam.ActionGitMerge)).Post("/change-requests/{number}/merge", deps.Git.MergeChangeRequest)
							r.With(write).Post("/change-requests/{number}/reviewers", deps.Git.RequestReviewers)
							r.With(write).Post("/change-requests/{number}/threads/{threadId}/replies", deps.Git.ReplyThread)
							r.With(write).Post("/change-requests/{number}/threads/{threadId}/resolution", deps.Git.ResolveThread)
							r.With(write).Post("/subjects/{kind}/{number}/comments", deps.Git.PostComment)
							r.With(write).Post("/subjects/{kind}/{number}/labels", deps.Git.AddLabels)
							r.With(write).Put("/subjects/{kind}/{number}/assignees", deps.Git.SetAssignees)
							r.With(write).Post("/checks/rerun", deps.Git.RerunChecks)
						})
					})
				}

				r.With(require.ProjectOrWorkspace(iam.ActionProjectsRead)).Get("/", deps.Project.GetProject)
				r.With(require.Project(iam.ActionProjectsWrite)).Patch("/", deps.Project.UpdateProject)
				r.With(require.Project(iam.ActionProjectsDelete)).Delete("/", deps.Project.DeleteProject)
				r.With(require.Project(iam.ActionProjectsWrite), require.ProjectMove()).Put("/group", deps.Project.MoveProject)
				// The caller's own shortcuts: whoever may open the project may keep one.
				r.With(require.ProjectOrWorkspace(iam.ActionProjectsRead)).Put("/star", deps.Project.StarProject)
				r.With(require.ProjectOrWorkspace(iam.ActionProjectsRead)).Put("/opened", deps.Project.RecordProjectOpened)
				r.With(require.Project(iam.ActionProjectsWrite)).Patch("/jev-config", deps.Project.UpdateJevConfig)
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/jev-config/test", deps.Project.TestJevConfig)

				// Avatar
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/avatar/initiate-upload", deps.Project.InitiateAvatarUpload)
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/avatar/complete-upload", deps.Project.CompleteAvatarUpload)
				r.With(require.Project(iam.ActionProjectsWrite)).Delete("/avatar", deps.Project.DeleteAvatar)

				// Activity log
				r.With(require.Project(iam.ActionProjectActivitiesRead)).Get("/activities", deps.ProjectActivity.ListActivities)

				// Exports — asynchronous dumps of project data. Every route needs
				// project.export, including list/get/download: an export is the
				// whole project in one file, so even seeing that one exists, or
				// fetching it, is gated like requesting it.
				r.Route("/exports", func(r chi.Router) {
					r.With(require.Project(iam.ActionProjectExport)).Post("/", deps.ProjectExport.RequestExport)
					r.With(require.Project(iam.ActionProjectExport)).Get("/", deps.ProjectExport.ListExports)
					r.With(require.Project(iam.ActionProjectExport)).Get("/{exportId}", deps.ProjectExport.GetExport)
					r.With(require.Project(iam.ActionProjectExport)).Get("/{exportId}/download", deps.ProjectExport.DownloadExport)
				})

				// Imports into the project: anyone who can read the project
				// can follow one; retrying runs it again with the stored
				// credentials, which takes projects:import and project write
				// access.
				if deps.ProjectImport != nil {
					r.Route("/imports", func(r chi.Router) {
						r.With(require.Project(iam.ActionProjectsRead)).Get("/", deps.ProjectImport.ListImports)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{importId}", deps.ProjectImport.GetImport)
						r.With(require.Project(iam.ActionProjectsWrite), require.Global(iam.ActionProjectsImport)).
							Post("/{importId}/retry", deps.ProjectImport.RetryImport)
					})
				}

				// Members
				r.Route("/members", func(r chi.Router) {
					r.With(require.Project(iam.ActionProjectMembersRead)).Get("/", deps.Project.ListMembers)
					// role_ids names the roles the new member (or invited agent) is
					// given: the caller needs roles:assign on each one inside this project.
					r.With(require.Project(iam.ActionProjectMembersWrite), require.AssignNewProjectPrincipalRoles()).Post("/", deps.Project.AddMember)
					r.Get("/me/permissions", deps.Project.GetMyProjectPermissions)
					// Batch form of the line above for per-event authorization in
					// services/realtime: the middleware evaluates each pair as the
					// caller, the handler writes the answers. Gates nothing.
					r.With(httpmw.ProbeAccess(deps.IAM, "projectId", deps.Conversations)).Post("/me/permissions/check", deps.Project.CheckMyAccess)
					r.With(require.Project(iam.ActionProjectMembersWrite)).Patch("/{memberId}", deps.Project.UpdateMember)
					r.With(require.Project(iam.ActionProjectMembersWrite)).Delete("/{memberId}", deps.Project.RemoveMember)
					if deps.Role != nil {
						// A member's roles within this project (replace-set). Only
						// roles:assign is required, checked on each role added or
						// removed; project.members:write is not.
						r.With(require.Project(iam.ActionProjectMembersRead)).Get("/{memberId}/roles", deps.Role.ListMemberRoles)
						r.With(require.AssignMemberRoles()).Put("/{memberId}/roles", deps.Role.ReplaceMemberRoles)
					}
				})

				// Access requests. Anyone signed in may ask: whoever does cannot
				// open the project, and the answer never says whether it exists.
				// Granting one is adding the member, above; seeing and declining
				// them takes the same project.members:write.
				r.Post("/access-requests", deps.Project.RequestAccess)
				r.With(require.Project(iam.ActionProjectMembersWrite)).Get("/access-requests", deps.Project.ListAccessRequests)
				r.With(require.Project(iam.ActionProjectMembersWrite)).Delete("/access-requests/{userId}", deps.Project.DeclineAccessRequest)

				// IAM roles owned by the project (plus, for listing and reading, the
				// platform roles that may be attached here). Resources:
				// "project/{projectId}/role/*" (list, create) and
				// ".../role/{roleId}"; saving a policy needs only roles:write,
				// and the service keeps its resources inside the project. The
				// helper routes mirror /roles/* and need roles:read on the
				// project.
				if deps.Role != nil {
					r.Route("/roles", func(r chi.Router) {
						r.With(require.ProjectRoleCollection(iam.ActionRolesRead)).Get("/", deps.Role.List)
						r.With(require.ProjectRoleCollection(iam.ActionRolesWrite)).Post("/", deps.Role.Create)
						r.With(require.Project(iam.ActionRolesRead)).Get("/actions", deps.Role.Actions)
						r.With(require.Project(iam.ActionRolesRead)).Get("/attribute-schema", deps.Role.AttributeSchema)
						r.With(require.Project(iam.ActionRolesRead)).Post("/validate", deps.Role.Validate)
						// Naming a principal in the body exposes that principal's
						// workspace-wide grants, so it additionally needs roles:read on
						// role/* (the same rule as POST /roles/simulate); a bare policy
						// can be simulated with project roles:read alone.
						r.With(require.Project(iam.ActionRolesRead), require.SimulateWithPrincipal()).Post("/simulate", deps.Role.Simulate)
						r.With(require.ProjectRole(iam.ActionRolesRead)).Get("/{roleId}", deps.Role.Get)
						r.With(require.ProjectRole(iam.ActionRolesWrite)).Put("/{roleId}", deps.Role.Update)
						r.With(require.ProjectRole(iam.ActionRolesWrite)).Delete("/{roleId}", deps.Role.Delete)
					})
				}

				// Task types — project *schema* (which task types exist).
				// Redefining the type list is gated on
				// project.settings.task_types:write, a different capability
				// from editing a task's own content (see authz.
				// PermissionProjectSettingsTaskTypesWrite's doc comment);
				// viewing it is gated on tasks:read like the type list's own
				// consumer (a task's type badge) rather than a dedicated
				// read permission — no meaningful boundary in seeing what
				// types exist that isn't already crossed by seeing the tasks
				// that use them.
				r.Route("/task-types", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTaskTypes)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Post("/", deps.Task.CreateTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Patch("/{typeId}", deps.Task.UpdateTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Delete("/{typeId}", deps.Task.DeleteTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Put("/{typeId}/set-default", deps.Task.SetDefaultTaskType)
				})

				// Task statuses — project *schema* (which statuses exist,
				// their order, which is the default), same split as task
				// types above (view via tasks:read, redefine via
				// project.settings.task_statuses:write). Moving a task
				// *between* existing statuses (PATCH /tasks/{id}, or
				// drag-and-drop via /views/{id}/task-positions below) stays
				// on tasks:write — that's editing a task, not the status
				// list.
				r.Route("/task-statuses", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTaskStatuses)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Post("/", deps.Task.CreateTaskStatus)
					// Static /positions must be registered before /{statusId}.
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Put("/positions", deps.Task.ReorderTaskStatuses)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Patch("/{statusId}", deps.Task.UpdateTaskStatus)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Delete("/{statusId}", deps.Task.DeleteTaskStatus)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Put("/{statusId}/set-default", deps.Task.SetDefaultTaskStatus)
				})

				// Automation graph — reuses the workflows:read/write permission
				// keys (already seeded on every default/project role) rather
				// than introducing automations.* and a permission-backfill
				// migration.
				if deps.Automation != nil {
					r.Route("/automations", func(r chi.Router) {
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/", deps.Automation.ListAutomations)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/", deps.Automation.CreateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}", deps.Automation.GetAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Patch("/{automationId}", deps.Automation.UpdateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}", deps.Automation.DeleteAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/activate", deps.Automation.ActivateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/deactivate", deps.Automation.DeactivateAutomation)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/nodes", deps.Automation.AddAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Patch("/{automationId}/nodes/{nodeId}", deps.Automation.UpdateAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}/nodes/{nodeId}", deps.Automation.RemoveAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/nodes/{nodeId}/webhook-token", deps.Automation.GenerateWebhookToken)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/edges", deps.Automation.AddAutomationEdge)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}/edges/{edgeId}", deps.Automation.RemoveAutomationEdge)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/runs", deps.Automation.ListAutomationRuns)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/runs/{runId}/steps", deps.Automation.ListAutomationRunSteps)
					})
					r.With(require.Project(iam.ActionWorkflowsRead)).Get("/automation-dependency-map", deps.Automation.GetAutomationDependencyMap)
					r.With(require.Project(iam.ActionWorkflowsRead)).Get("/automation-plugin-node-types", deps.Automation.ListPluginNodeTypes)
				}

				// Sprints
				r.Route("/sprints", func(r chi.Router) {
					r.With(require.Project(iam.ActionSprintsRead)).Get("/", deps.Sprint.ListSprints)
					r.With(require.Project(iam.ActionSprintsWrite)).Post("/", deps.Sprint.CreateSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsRead)).Get("/{sprintId}", deps.Sprint.GetSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Patch("/{sprintId}", deps.Sprint.UpdateSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Delete("/{sprintId}", deps.Sprint.DeleteSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Post("/{sprintId}/complete", deps.Sprint.CompleteSprint)
				})

				// Views — gated on their own views:read/write, not a
				// borrowed sprints:read/write (there was no dedicated
				// permission for the view resource itself before). Moving a
				// *task* within a view (below) stays on tasks.*.
				r.Route("/views", func(r chi.Router) {
					r.With(require.Project(iam.ActionViewsRead)).Get("/", deps.View.ListViews)
					r.With(require.Project(iam.ActionViewsWrite), require.ViewCreate()).Post("/", deps.View.CreateView)
					// Static /positions must be registered before /{viewId}.
					r.With(require.Project(iam.ActionViewsWrite), require.ViewReorderItems()).Put("/positions", deps.View.ReorderViews)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Get("/{viewId}", deps.View.GetView)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsWrite)).Patch("/{viewId}", deps.View.UpdateView)
					// Personal (per-user) view config: only needs read access to
					// the view — a viewer may sort/filter their own view without
					// permission to mutate the shared view.
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Put("/{viewId}/config", deps.View.UpdateMyViewConfig)
					// Clearing a personal override needs no more privilege
					// than setting one.
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Delete("/{viewId}/config", deps.View.ClearMyViewConfig)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsWrite)).Delete("/{viewId}", deps.View.DeleteView)
					r.With(require.Project(iam.ActionTasksRead)).Get("/{viewId}/task-positions", deps.View.ListTaskPositions)
					r.With(require.Project(iam.ActionTasksWrite), require.TaskPositionItems()).Put("/{viewId}/task-positions", deps.View.BulkMoveTasks)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Put("/{viewId}/task-positions/{taskId}", deps.View.MoveTask)
				})

				// Tasks
				r.Route("/tasks", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTasks)
					r.With(require.Project(iam.ActionTasksRead)).Get("/count", deps.Task.CountTasks)
					r.With(require.Project(iam.ActionTasksRead)).Get("/columns", deps.Task.ListTaskColumns)
					r.With(require.Project(iam.ActionTasksRead)).Get("/view", deps.Task.GetTaskView)
					r.With(require.Project(iam.ActionTasksRead)).Get("/tags", deps.Task.ListTags)
					r.With(require.Project(iam.ActionTasksWrite), require.TaskCreate()).Post("/", deps.Task.CreateTask)
					// Bulk edits name their tasks in the body; each task is
					// authorized as a single update or delete would be.
					r.With(require.Project(iam.ActionTasksWrite), require.TaskBulkChange()).Post("/bulk-update", deps.Task.BulkUpdateTasks)
					r.With(require.Project(iam.ActionTasksDelete), require.TaskBulkItems()).Post("/bulk-delete", deps.Task.BulkDeleteTasks)
					r.With(require.TaskByNumber(iam.ActionTasksRead)).Get("/by-number/{taskNumber}", deps.Task.GetTaskByNumber)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{taskId}", deps.Task.GetTask)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.TaskChange()).Patch("/{taskId}", deps.Task.UpdateTask)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksDelete)).Delete("/{taskId}", deps.Task.DeleteTask)

					if deps.Agent != nil {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Post("/{taskId}/write-with-ai", deps.Agent.WriteTaskDescriptionWithAI)
					}

					if deps.Initiative != nil {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead),
							require.Global(iam.ActionInitiativesRead)).Get("/{taskId}/initiatives", deps.Initiative.ListForTask)
					}

					// Activities
					r.Route("/{taskId}/activities", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Task.ListTaskActivities)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksComment)).Post("/comments", deps.Task.AddComment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksComment)).Patch("/comments/{commentId}", deps.Task.UpdateComment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksComment)).Delete("/comments/{commentId}", deps.Task.DeleteComment)
					})

					// Links
					if deps.Git != nil {
						task := func(a iam.Action) func(http.Handler) http.Handler {
							return require.ProjectEntity("task", "taskId", resTask, a)
						}
						r.With(task(iam.ActionTasksRead)).Get("/{taskId}/git", deps.Git.GetTaskGit)
						// Linking records which request or branch belongs to the task,
						// after asking the platform it exists: changing the task, and
						// reading the repository through the bot. Creating a branch
						// writes to the repository, so it also needs git:write.
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead)).Post("/{taskId}/git/change-requests", deps.Git.LinkTaskChangeRequest)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead)).Delete("/{taskId}/git/change-requests/{number}", deps.Git.UnlinkTaskChangeRequest)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead)).Post("/{taskId}/git/branches", deps.Git.LinkTaskBranch)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitWrite)).Post("/{taskId}/git/branches/new", deps.Git.CreateTaskBranch)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead)).Delete("/{taskId}/git/branches", deps.Git.UnlinkTaskBranch)
					}
					r.Route("/{taskId}/links", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Task.ListTaskLinks)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).With(require.TaskLinkTarget()).Post("/", deps.Task.CreateTaskLink)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Delete("/{linkId}", deps.Task.DeleteTaskLink)
					})

					// Attachments
					r.Route("/{taskId}/attachments", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Attachment.ListTaskAttachments)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Post("/initiate-upload", deps.Attachment.InitiateUpload)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Post("/complete-upload", deps.Attachment.CompleteUpload)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/folders", deps.Attachment.ListFolders)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Post("/folders", deps.Attachment.CreateFolder)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}", deps.Attachment.GetTaskAttachment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}/download-url", deps.Attachment.GetDownloadURL)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}/content", deps.Attachment.GetAttachmentContent)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).Delete("/{attachmentId}", deps.Attachment.DeleteTaskAttachment)
					})
				})

				// Project-wide task links (e.g. the Gantt view's dependency
				// arrows). The listing is narrowed to links whose two tasks
				// the caller may read, so tasks:read on the project is enough.
				r.With(require.Project(iam.ActionTasksRead)).Get("/task-links", deps.Task.ListProjectTaskLinks)

				// Custom field definitions — project schema, same split as
				// task types/statuses above (view via tasks:read, redefine
				// via project.settings.custom_fields:write).
				r.Route("/custom-fields", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListCustomFieldDefinitions)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Post("/", deps.Task.CreateCustomFieldDefinition)
					r.With(require.Project(iam.ActionTasksRead)).Get("/{fieldId}", deps.Task.GetCustomFieldDefinition)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Patch("/{fieldId}", deps.Task.UpdateCustomFieldDefinition)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Delete("/{fieldId}", deps.Task.DeleteCustomFieldDefinition)
				})

				// Documentation
				r.Route("/docs", func(r chi.Router) {
					// Folders
					r.Route("/folders", func(r chi.Router) {
						r.With(require.Project(iam.ActionDocsRead)).Get("/", deps.Document.ListFolders)
						r.With(require.Project(iam.ActionDocsRead)).Get("/{folderId}/path", deps.Document.GetFolderPath)
						r.With(require.Project(iam.ActionDocsWrite)).Post("/", deps.Document.CreateFolder)
						r.With(require.Project(iam.ActionDocsWrite), require.DocTree(httpmw.DocTreeMove, "folderId")).Patch("/{folderId}", deps.Document.UpdateFolder)
						r.With(require.Project(iam.ActionDocsDelete), require.DocTree(httpmw.DocTreeTrash, "folderId")).Delete("/{folderId}", deps.Document.DeleteFolder)
					})

					// Documents — search (registered before /{docId} so "search"
					// isn't parsed as a document ID)
					r.With(require.Project(iam.ActionDocsRead)).Get("/search", deps.Document.SearchDocuments)

					// Documents — by path (also before /{docId}). The gate
					// can only check the project: the folder and document
					// are known once the path is resolved, and the handler
					// authorizes them then (docs:read on the document,
					// docs:write on the folder or document it writes).
					r.With(require.Project(iam.ActionDocsRead)).Get("/by-path", deps.Document.GetDocumentByPath)
					r.With(require.Project(iam.ActionDocsWrite)).Put("/by-path", deps.Document.PutDocumentByPath)

					// Documents — change feed and batch read (also before /{docId}).
					r.With(require.Project(iam.ActionDocsRead)).Get("/changes", deps.Document.ListChanges)
					r.With(require.Project(iam.ActionDocsRead)).Post("/batch-get", deps.Document.BatchGetDocuments)

					// Documents — collection. view_id lists or creates the
					// notes of a note view, which also need views:read on it.
					r.With(require.Project(iam.ActionDocsRead), require.DocView()).Get("/", deps.Document.ListDocuments)
					r.With(require.Project(iam.ActionDocsWrite), require.DocCreate(), require.DocView()).Post("/", deps.Document.CreateDocument)

					// Documents — single item
					r.Route("/{docId}", func(r chi.Router) {
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/", deps.Document.GetDocument)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/markdown", deps.Document.DownloadMarkdown)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite), require.DocChange()).Patch("/", deps.Document.UpdateDocument)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsDelete), require.DocTree(httpmw.DocTreeTrash, "docId")).Delete("/", deps.Document.DeleteDocument)

						// Snapshots
						r.Route("/snapshots", func(r chi.Router) {
							r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/", deps.Document.ListSnapshots)
							r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/{snapshotId}", deps.Document.GetSnapshot)
						})

						// Activity log
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/activities", deps.Document.ListActivities)

						// Comments
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/comments", deps.Document.AddComment)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Patch("/comments/{commentId}", deps.Document.UpdateComment)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Delete("/comments/{commentId}", deps.Document.DeleteComment)

						// Doc file uploads
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/files/initiate-upload", deps.DocFile.InitiateDocUpload)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/files/complete-upload", deps.DocFile.CompleteDocUpload)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/files/{fileId}/download-url", deps.DocFile.GetDocFileDownloadURL)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Delete("/files/{fileId}", deps.DocFile.DeleteDocFile)
					})
				})

				// Files (project scope): the project's folders and files, including
				// the default folders for task attachments, doc files and screenshots.
				if deps.File != nil {
					r.Route("/files", func(r chi.Router) {
						mountFileRoutes(r, deps.File, require.Project(iam.ActionFilesRead), require.Project(iam.ActionFilesWrite), require.FileDocs, require.FileTask, require.DocTree, require.Project(iam.ActionTasksRead))
					})
				}

				// Configuration bundles: export Agent and Automation
				// configuration as a paca.config/v1 file, and preview/apply an
				// uploaded one.
				if deps.ConfigBundle != nil {
					r.Route("/config-bundles", func(r chi.Router) {
						r.With(require.Project(iam.ActionAgentsRead), require.ConfigBundleExport()).Post("/export", deps.ConfigBundle.ExportAgents)
						r.With(require.Project(iam.ActionAgentsRead)).Post("/preview", deps.ConfigBundle.PreviewBundle)
						// Apply creates agents with a membership and caller-supplied
						// roles: the same gates as POST /agents (GHSA-xxc8-ggm7-vmxp).
						// Workflow write is checked by the handler only when the
						// uploaded bundle contains an Automation.
						r.With(require.Project(iam.ActionAgentsWrite, iam.ActionProjectMembersWrite), require.AssignNewProjectPrincipalRoles()).Post("/apply", deps.ConfigBundle.ApplyBundle)
						// An n8n workflow becomes one Automation and nothing else, so
						// both steps need only what creating an Automation does.
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/n8n/preview", deps.ConfigBundle.PreviewN8nWorkflow)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/n8n/apply", deps.ConfigBundle.ApplyN8nWorkflow)
					})
				}

				// Agents
				if deps.Agent != nil {
					r.Route("/agents", func(r chi.Router) {
						r.With(require.Project(iam.ActionAgentsRead)).Get("/", deps.Agent.ListAgents)
						// CreateAgent inserts a project_members row bound to a
						// caller-supplied role_ids (each needs roles:assign), which is a
						// membership-granting operation — so, like the sibling
						// POST /members below, it requires project.members:write
						// in addition to agents:write (GHSA-xxc8-ggm7-vmxp).
						r.With(require.Project(iam.ActionAgentsWrite, iam.ActionProjectMembersWrite), require.AssignNewProjectPrincipalRoles()).Post("/", deps.Agent.CreateAgent)
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}", deps.Agent.GetAgent)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Patch("/{agentId}", deps.Agent.UpdateAgent)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}", deps.Agent.DeleteAgent)

						// Git identity: the agent's own bot on a Git platform. Creating or
						// deleting one touches the platform, so it also needs the
						// workspace-level git.identities:manage.
						if deps.Git != nil {
							// Which Git events start this agent; configuring it is agent configuration.
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/git/triggers", deps.Git.ListAgentTriggers)
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Put("/{agentId}/git/triggers/{kind}", deps.Git.SetAgentTrigger)
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/git/identity", deps.Git.ListAgentIdentities)
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Global(iam.ActionGitIdentitiesManage)).Post("/{agentId}/git/identity/setup", deps.Git.BeginAgentSetup)
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Global(iam.ActionGitIdentitiesManage)).Delete("/{agentId}/git/identity", deps.Git.DeleteAgentIdentity)
							// Install the agent's own identity on one more account: agent
							// configuration plus the project's git:write that linking uses.
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Project(iam.ActionGitWrite)).Post("/{agentId}/git/identity/access/begin", deps.Git.BeginAgentAccess)
						}

						// ACP local bridge
						r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/acp-bridge-token", deps.Agent.GenerateACPBridgeToken)
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/acp-bridge-status", deps.Agent.GetACPBridgeStatus)
						r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/mcp-agent-key", deps.Agent.GenerateAgentMCPKey)
						if deps.OAuthConsent != nil {
							r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Get("/{agentId}/oauth-consent", deps.OAuthConsent.ShowAgent)
							r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/oauth-consent", deps.OAuthConsent.DecideAgent)
						}

						// Provider CLI — Write, not Read: it runs a live probe inside the
						// agent's environment and persists cli_login_verified_at.
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/verify-cli-login", deps.Agent.VerifyCLILogin)

						// Avatar
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/avatar/initiate-upload", deps.Agent.InitiateAvatarUpload)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/avatar/complete-upload", deps.Agent.CompleteAvatarUpload)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}/avatar", deps.Agent.DeleteAvatar)

						// Activity feed
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/activities", deps.Agent.ListAgentActivities)

						// MCP servers
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/mcp-servers", deps.Agent.ListMCPServers)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/mcp-servers", deps.Agent.AddMCPServer)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Patch("/{agentId}/mcp-servers/{serverId}", deps.Agent.UpdateMCPServer)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Delete("/{agentId}/mcp-servers/{serverId}", deps.Agent.DeleteMCPServer)

						// Skills
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/skills", deps.Agent.ListSkills)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/skills", deps.Agent.AddSkill)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Patch("/{agentId}/skills/{skillId}", deps.Agent.UpdateSkill)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Delete("/{agentId}/skills/{skillId}", deps.Agent.DeleteSkill)

						// Environment variables
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/env-vars", deps.Agent.ListEnvVars)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/env-vars", deps.Agent.AddEnvVar)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Patch("/{agentId}/env-vars/{envVarId}", deps.Agent.UpdateEnvVar)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Delete("/{agentId}/env-vars/{envVarId}", deps.Agent.DeleteEnvVar)

						// Hooks
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/hooks", deps.Agent.ListHooks)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Post("/{agentId}/hooks", deps.Agent.AddHook)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Patch("/{agentId}/hooks/{hookId}", deps.Agent.UpdateHook)
						r.With(require.AgentManage(iam.ActionAgentsWrite), require.Control("agentId")).Delete("/{agentId}/hooks/{hookId}", deps.Agent.DeleteHook)

						// Chat sessions. A session's messages ARE a conversation, so
						// these are gated on conversations:read/write, not agents.*
						// (which governs the agent entity's own configuration —
						// MCP servers, skills, env vars, etc). Starting a session
						// and sending into one both create/drive a conversation (a
						// real agent turn, possibly inside a live sandbox) — Write,
						// the same tier as every conversation-mutating route below.
						// Auto mode's resolve step — no {agentId} yet (that's the
						// whole point), so it checks the project.
						r.With(require.Project(iam.ActionConversationsWrite)).
							Post("/resolve-auto", deps.Agent.ResolveAutoAgent)
						// require.AgentUse authorizes on
						// project/{projectId}/agent/{agentId}, so a role scoped
						// to one agent applies (see guards). The handlers bind
						// the URL agent to the session/conversation they load.
						r.With(require.AgentUse(iam.ActionConversationsRead)).
							Get("/{agentId}/chat-sessions", deps.Agent.ListChatSessions)
						r.With(require.AgentUse(iam.ActionConversationsWrite), require.ChatEnvironment()).
							Post("/{agentId}/chat-sessions", deps.Agent.StartChatSession)
						r.With(require.AgentUse(iam.ActionConversationsWrite), require.SessionEnvironment()).
							Post("/{agentId}/chat-sessions/{sessionId}/messages", deps.Agent.SendChatMessage)
					})
				}

				// Project-wide annotation search — unlike the annotation
				// routes nested under one specific port forward (below,
				// inside Environments), this searches across every port
				// forward in the project. Backs BlockNote mention search,
				// the agent conversation's attach-context picker, and the
				// MCP list_annotations/get_annotation tools.
				if deps.Annotation != nil {
					r.Route("/annotations", func(r chi.Router) {
						r.With(require.Project(iam.ActionAnnotationsRead)).Get("/", deps.Annotation.SearchInProject)
						r.With(require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}", deps.Annotation.GetInProject)
					})
				}

				// Environments (static, long-lived sandboxes — see
				// docs/ai-agent/environment-management.md). Gated on their
				// own dedicated environments:read/write/connect permissions
				// rather than reusing agents:read/write: managing an
				// environment's configuration (Write) is a distinct
				// capability from gaining a live interactive session inside
				// it (Connect — terminal-ticket only), so the two need to be
				// grantable independently.
				if deps.Environment != nil {
					r.Route("/environments", func(r chi.Router) {
						r.With(require.Project(iam.ActionEnvironmentsRead)).Get("/", deps.Environment.ListEnvironments)
						r.With(require.Project(iam.ActionEnvironmentsWrite)).Post("/", deps.Environment.CreateEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}", deps.Environment.GetEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Patch("/{environmentId}", deps.Environment.UpdateEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Delete("/{environmentId}", deps.Environment.DeleteEnvironment)

						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/start", deps.Environment.StartEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/stop", deps.Environment.StopEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/restart", deps.Environment.RestartEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/heartbeat", deps.Environment.Heartbeat)
						// Read-gated like Browse/ListFolders above — a live
						// probe, not a mutating action, and the create-agent
						// dialog's own "Verify login" button needs this before
						// the agent (and its own agents:write-gated verify
						// endpoint) exists yet — see EnvironmentHandler.
						// VerifyCLILogin's own doc comment.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/verify-cli-login", deps.Environment.VerifyCLILogin)
						// Every {environmentId} route is authorized on
						// project/{projectId}/environment/{environmentId}
						// (require.Environment), so an environment-scoped role
						// applies to all of them.

						// Mints a ticket for agent-runner's live-usage
						// WebSocket (internal/acpbridge/stats.go). Not a
						// mutating action, but it does hand the caller a live
						// feed of what's running inside the container, so it
						// is gated on the environment resource like the rest.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/stats-ticket", deps.Environment.StatsTicket)

						// Folders
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/folders", deps.Environment.ListFolders)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/folders", deps.Environment.AddFolder)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Delete("/{environmentId}/folders/{folderId}", deps.Environment.DeleteFolder)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/browse", deps.Environment.BrowseFolder)

						// SSH keys — registering/removing a key grants shell
						// access the same way the terminal ticket below does
						// (the ssh command connects as root), so this is
						// gated on Connect, not Write, mirroring
						// TerminalTicket: a Write-only member can configure
						// the environment but shouldn't be able to mint
						// themselves shell access this way, and a
						// Connect-only member gains nothing new here since
						// they can already open a root shell via the
						// browser terminal.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/ssh-keys", deps.Environment.ListSSHKeys)
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Post("/{environmentId}/ssh-keys", deps.Environment.AddSSHKey)
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Delete("/{environmentId}/ssh-keys/{keyId}", deps.Environment.DeleteSSHKey)

						// Port forwards
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/port-forwards", deps.Environment.ListPortForwards)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/port-forwards", deps.Environment.AddPortForward)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).
							Get("/{environmentId}/port-forwards/{portForwardId}", deps.Environment.GetPortForward)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).
							Delete("/{environmentId}/port-forwards/{portForwardId}", deps.Environment.DeletePortForward)

						// Browser terminal — a minted ticket grants an
						// interactive shell inside the environment's
						// container, so this is gated on the dedicated
						// Connect permission, not Write: being able to
						// configure an environment doesn't by itself imply
						// being able to open a shell inside it.
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Post("/{environmentId}/terminal-ticket", deps.Environment.TerminalTicket)

						// Page annotations — on-page comments pinned via the
						// Paca browser extension (apps/extension), created
						// directly against this API from a content script
						// running on the environment's own forwarded preview
						// page (see corsMiddleware's same-hostname branch
						// below for how that's authenticated). Nested under
						// the specific port forward, not the environment
						// directly: a comment belongs to one port forward's
						// running app, and an environment can have several.
						// Resolve is a separate tier from Write, same
						// reasoning as Connect above: triaging/dismissing a
						// comment shouldn't require the ability to author or
						// delete one. Gated on the environment resource
						// (require.Environment), except create-task's
						// tasks:write, which is about the project's tasks and
						// stays a project gate. Routes on one annotation are
						// also authorized on the annotation itself
						// (project/{projectId}/annotation/{annotationId}), so a
						// Deny on it or a role limited to some annotations
						// applies; the two list routes are filtered to the
						// readable annotations in SQL (see AnnotationHandler).
						if deps.Annotation != nil {
							r.Route("/{environmentId}/port-forwards/{portForwardId}/annotations", func(r chi.Router) {
								r.With(require.Environment(iam.ActionAnnotationsRead)).Get("/", deps.Annotation.List)
								// The four POST routes below all decode their
								// body with plain encoding/json, which parses
								// JSON regardless of the declared Content-Type
								// — so httpmw.RequireJSONContentType is what
								// actually makes that header meaningful. These
								// routes are reachable via the SameSite=None
								// domainauth.ScopeAnnotation cookie (see
								// AuthHandler.setAnnotationTokenCookies and
								// httpmw.AnnotationExtensionPathPattern);
								// without this, a cross-site request using a
								// CORS-safelisted Content-Type (e.g.
								// text/plain) would count as a "simple
								// request" under the Fetch spec, skip CORS
								// preflight entirely, and still be parsed —
								// cookie attached — regardless of
								// corsMiddleware's same-hostname check, which
								// only ever gates a *preflighted* request.
								r.With(require.Environment(iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).Post("/", deps.Annotation.Create)
								r.With(require.Environment(iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/upload-url", deps.Annotation.InitiateScreenshotUpload)
								r.With(require.Environment(iam.ActionAnnotationsRead), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}", deps.Annotation.Get)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/complete-upload", deps.Annotation.CompleteScreenshotUpload)
								r.With(require.Environment(iam.ActionAnnotationsRead), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}/screenshot-url", deps.Annotation.GetScreenshotURL)
								r.With(require.Environment(iam.ActionAnnotationsResolve), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsResolve)).Patch("/{annotationId}/resolve", deps.Annotation.Resolve)
								r.With(require.Environment(iam.ActionAnnotationsResolve), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsResolve)).Patch("/{annotationId}/reopen", deps.Annotation.Reopen)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/comments", deps.Annotation.AddComment)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), require.Project(iam.ActionTasksWrite), require.TaskCreate(), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/create-task", deps.Annotation.CreateTask)
							})
						}
					})
				}

				// Conversations. Gated on their own conversations:read/write
				// permissions (not agents.*, which governs the agent entity's
				// configuration — see the chat-sessions block above for the
				// same split).
				if deps.Conversation != nil {
					r.Route("/conversations", func(r chi.Router) {
						r.With(require.Project(iam.ActionConversationsRead)).Get("/", deps.Conversation.ListConversations)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead), require.ConversationAgent(iam.ActionConversationsRead)).Get("/{conversationId}", deps.Conversation.GetConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead), require.ConversationAgent(iam.ActionConversationsRead)).Get("/{conversationId}/events", deps.Conversation.ListConversationEvents)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite)).Post("/{conversationId}/stop", deps.Conversation.StopConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite)).Post("/{conversationId}/pause", deps.Conversation.PauseConversation)
						// A person's web session only. The agent that asks runs as
						// the user of its computer and can read the sign-ins and API
						// keys saved there, its own and that user's, so with any of
						// those it could approve its own request.
						r.With(httpmw.RequireJWTAuth(), require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite)).Post("/{conversationId}/permission-requests/{requestId}/answer", deps.Conversation.AnswerPermissionRequest)
						// Write, like stop/pause: a retry dispatches a real
						// agent turn.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite), require.RetryEnvironment()).Post("/{conversationId}/retry", deps.Conversation.RetryConversation)
						// Heartbeat deliberately stays Read: it's a passive
						// "I'm still watching this" keep-alive (see
						// Service.Heartbeat's doc comment) fired by any open tab,
						// not a control action — a viewer legitimately watching a
						// running conversation shouldn't cause it to idle-timeout
						// out from under them.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead), require.ConversationAgent(iam.ActionConversationsRead)).Post("/{conversationId}/heartbeat", deps.Conversation.Heartbeat)
						// Write, not Read: sending a message resumes/drives the
						// conversation (dispatches a real agent turn), the same
						// capability tier as stop/pause above — a viewer (read
						// only) must not be able to steer a conversation just
						// because they can see it.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite), require.ConversationEnvironment()).Post("/{conversationId}/messages", deps.Conversation.SendConversationMessage)
						// Rename/delete — same Write tier as stop/pause/messages above.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite), httpmw.RequireJSONContentType()).
							Patch("/{conversationId}", deps.Conversation.UpdateConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), require.ConversationAgent(iam.ActionConversationsWrite)).Delete("/{conversationId}", deps.Conversation.DeleteConversation)
					})
				}
			})

			// Bundled skills — public listing, same policy as /plugins below.
			if deps.Skills != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.OptionalAuthn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/skills", deps.Skills.ListSkills)
				})
			}

			// Plugin bundle files (frontend / MCP / skills) — public static
			// assets, exactly what the gateway serves from disk in local mode.
			// Only reachable by the gateway in PLUGINS_STORE=s3 mode, where the
			// bucket is private.
			if deps.PluginAssets != nil {
				r.Get("/plugin-assets/{kind}/{name}/*", deps.PluginAssets.Serve)
			}

			// Plugin routes
			if deps.Plugin != nil {
				// Public listing — optional auth
				r.Group(func(r chi.Router) {
					r.Use(httpmw.OptionalAuthn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/plugins", deps.Plugin.ListPlugins)
				})

				// Plugin proxy — no authentication enforced at router level;
				// per-route middleware policy is applied inside ProxyRequest.
				r.Handle("/plugins/{pluginId}/*", http.HandlerFunc(deps.Plugin.ProxyRequest))

				// Admin plugin management
				// Gated on plugins:read/write (previously borrowed
				// users:write as a rough "is this someone important" proxy
				// — there was no dedicated permission for plugin
				// management).
				r.Route("/admin/plugins", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.With(require.Global(iam.ActionPluginsRead)).Get("/marketplace", deps.Plugin.ListMarketplacePlugins)
					r.With(require.Global(iam.ActionPluginsWrite)).Post("/marketplace/install", deps.Plugin.InstallMarketplacePlugin)
					r.With(require.Global(iam.ActionPluginsWrite)).Post("/", deps.Plugin.InstallPlugin)
					r.With(require.PlatformEntity("plugin", "pluginId", resPlugin, iam.ActionPluginsWrite)).Patch("/{pluginId}", deps.Plugin.UpdatePlugin)
					r.With(require.PlatformEntity("plugin", "pluginId", resPlugin, iam.ActionPluginsWrite)).Post("/{pluginId}/upgrade", deps.Plugin.UpgradeMarketplacePlugin)
					r.With(require.PlatformEntity("plugin", "pluginId", resPlugin, iam.ActionPluginsWrite)).Delete("/{pluginId}", deps.Plugin.DeletePlugin)
					if deps.PluginOutboundHost != nil {
						r.With(require.Global(iam.ActionPluginsRead)).Get("/outbound-hosts", deps.PluginOutboundHost.List)
						r.With(require.PlatformEntity("plugin", "pluginId", resPlugin, iam.ActionPluginsWrite)).Put("/{pluginId}/outbound-hosts/{host}", deps.PluginOutboundHost.Approve)
						r.With(require.PlatformEntity("plugin", "pluginId", resPlugin, iam.ActionPluginsWrite)).Delete("/{pluginId}/outbound-hosts/{host}", deps.PluginOutboundHost.Delete)
					}
				})

				// Admin extension settings
				r.Route("/admin/plugin-extension-settings", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Use(require.PluginInBody(iam.ActionPluginsWrite))
					r.Patch("/", deps.Plugin.UpdateExtensionSetting)
				})
			}

			// Automation webhook receiver — registered outside the
			// authenticated /projects/{projectId} group (same reasoning as
			// the plugin proxy above): the caller is an external system, not
			// a logged-in user, so it authenticates with its own secret
			// token (X-Webhook-Token header) checked inline by the handler
			// rather than router-level session/API-key middleware.
			if deps.Automation != nil {
				// Per client IP, in its own budget: high enough for a CI
				// system sending bursts from one address.
				r.With(authLimit(60*deps.AuthRateLimit)).Post("/webhooks/automations/{nodeId}", deps.Automation.ReceiveWebhook)
			}

			// Git platform webhooks — public for the same reason: the caller
			// is the Git platform. The delivery is verified by the provider
			// plugin (signature over the body, secret held by the plugin) and
			// {endpointKey} only selects which identity to verify against.
			if deps.Git != nil {
				// Per client IP, with a budget sized for the platform's few
				// delivery addresses rather than for a person typing a password.
				r.With(authLimit(60*deps.AuthRateLimit)).Post("/git/webhooks/{endpointKey}", deps.Git.ReceiveWebhook)

				// The instance's bot identities on Git platforms. A group, not
				// a /git sub-router, so it sits beside the public webhook route
				// above instead of shadowing it. Creating one creates an app or
				// bot on the platform, so every route needs the workspace-level
				// git.identities:manage.
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					manage := require.Global(iam.ActionGitIdentitiesManage)
					r.With(manage).Get("/git/providers", deps.Git.ListProviders)
					r.With(manage).Get("/git/identities", deps.Git.ListIdentities)
					r.With(manage).Post("/git/identities/setup", deps.Git.BeginSetup)
					r.With(manage).Post("/git/identities/setup/complete", deps.Git.CompleteSetup)
					r.With(require.PlatformEntity("git_identity", "identityId", resGitIdentity, iam.ActionGitIdentitiesManage)).Delete("/git/identities/{identityId}", deps.Git.DeleteIdentity)
				})
			}
		})
	})

	return r
}

// statusRecorder wraps http.ResponseWriter to capture the response status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// requestIDMiddleware attaches a UUID request ID to every request context and
// response header.
func requestIDMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-ID")
			if id == "" {
				id = uuid.NewString()
			}
			ctx := httpx.WithRequestID(r.Context(), id)
			w.Header().Set("X-Request-ID", id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// loggerMiddleware logs method, path, status, and latency via slog.
func loggerMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(sr, r)
			log.Info("http",
				"method", r.Method,
				"path", r.URL.Path,
				"status", sr.status,
				"latency_ms", time.Since(start).Milliseconds(),
				"request_id", httpx.RequestIDFromContext(r.Context()),
			)
		})
	}
}

// publicOAuthPathPattern matches the OAuth discovery, registration and token
// endpoints, which browser-based clients call from their own origin and which
// take no cookie.
var publicOAuthPathPattern = regexp.MustCompile(`^/(\.well-known/oauth-(protected-resource(/mcp)?|authorization-server)|oauth/(register|token|revoke))$`)

// corsMiddleware sets CORS headers per the given allow-list (CORS_ORIGINS).
// By default it is empty and no other origin may read a response: the web app
// is served from the API's own origin. "*" allows every origin (without
// credentials); otherwise only an exact-match Origin gets
// Access-Control-Allow-Origin echoed back. publicOAuthPathPattern always
// answers "*".
//
// One narrow exception, checked before any of those: a request whose
// Origin has the same hostname as this server's own Host header (port
// ignored) *and* whose path matches httpmw.AnnotationExtensionPathPattern
// gets its exact Origin echoed back with Access-Control-Allow-Credentials:
// true, regardless of CORS_ORIGINS. This is what lets the Paca browser
// extension's content script — running directly on a forwarded environment
// port, e.g. paca.example.com:31842 — call this API with `credentials:
// "include"` and actually have a token attached: cookies are scoped by
// hostname, not by port, so the browser already holds one there. Which
// token depends on scheme, though: SameSite ignores port but NOT scheme
// (modern browsers' "Schemeful Same-Site"), so access_token/refresh_token
// (SameSite=Lax/Strict) only ride along when the forwarded port happens to
// share the Paca app's own scheme; the domainauth.ScopeAnnotation pair
// (SameSite=None — see AuthHandler.setAnnotationTokenCookies) is what
// covers the far more common case where it doesn't. Either way, without
// this branch the *response* would still be blocked from the extension's
// own JS by CORS, cookies notwithstanding.
//
// The path check matters as much as the hostname check: the forwarded port
// serves the *user's own dev app*, not code Paca controls, so any script
// running there — not just the extension's content script — can make this
// exact same credentialed request. Scoping the exception to
// httpmw.AnnotationExtensionPathPattern means that page can, at most, act
// on page annotations (and read its own port-forward's identity) on the
// caller's behalf; without this scoping it would get free, ambient,
// full-API access to every account the caller happens to be signed in as
// (projects, tasks, docs, admin routes, ...) just because they had that
// page open — and for a ScopeAnnotation token specifically,
// middleware.applyAuthn enforces the exact same path restriction
// independently of CORS, so it's held even if this Origin check were ever
// loosened. Also can't be widened by CORS_ORIGINS — the pattern is fixed at
// compile time, not configuration.
func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowAll := false
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		if o == "*" {
			allowAll = true
			break
		}
		allowed[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			switch {
			case origin != "" && sameHostnameOrigin(origin, r.Host) &&
				httpmw.AnnotationExtensionPathPattern.MatchString(r.URL.Path):
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			case allowAll || publicOAuthPathPattern.MatchString(r.URL.Path):
				w.Header().Set("Access-Control-Allow-Origin", "*")
			case origin != "" && allowed[origin]:
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameHostnameOrigin reports whether origin (a request's Origin header,
// e.g. "https://paca.example.com:31842") has the same hostname as host (a
// request's Host header, e.g. "paca.example.com" or "paca.example.com:443")
// — ignoring port on both sides, and ignoring scheme entirely (a cookie's
// Secure flag, not this check, is what actually gates whether it's ever
// sent over plain HTTP in the first place). An unparseable origin never
// matches.
func sameHostnameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return false
	}
	reqHost := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		reqHost = h
	}
	return u.Hostname() == reqHost
}

// mountFileRoutes registers the file manager routes of one scope. read and
// write are that scope's gates (a project's files:*, or the general scope's
// platform-root files:*). Starring is per-user state, so it only needs read.
func mountFileRoutes(r chi.Router, h *handler.FileHandler, read, write func(http.Handler) http.Handler, docs func(iam.Action, ...httpmw.FileTarget) func(http.Handler) http.Handler, task func(iam.Action, httpmw.FileTarget) func(http.Handler) http.Handler, docTree func(httpmw.DocTreeOp, string) func(http.Handler) http.Handler, tasksRead func(http.Handler) http.Handler) {
	// Relations names the task a file is attached to, so a project also needs
	// tasks:read for it. tasksRead is nil for the general scope.
	if tasksRead == nil {
		tasksRead = func(next http.Handler) http.Handler { return next }
	}
	// In a project, anything in the Documentation subtree also needs the docs
	// action (docs:read to look, docs:write to change), on top of files:*.
	// Trashing or purging a document or a documentation folder also needs
	// docs:delete on it, which the tree gate below asks.
	// docs is nil for the general scope, which has no Documentation.
	docsRead := func(targets ...httpmw.FileTarget) func(http.Handler) http.Handler {
		if docs == nil {
			return func(next http.Handler) http.Handler { return next }
		}
		return docs(iam.ActionDocsRead, targets...)
	}
	docsWrite := func(targets ...httpmw.FileTarget) func(http.Handler) http.Handler {
		if docs == nil {
			return func(next http.Handler) http.Handler { return next }
		}
		return docs(iam.ActionDocsWrite, targets...)
	}
	// What is in a task's folder is the task's attachments, so changing it needs
	// tasks:write on that task, as the task's own attachment routes do. task is
	// nil for the general scope, which has no tasks.
	taskWrite := func(target httpmw.FileTarget) func(http.Handler) http.Handler {
		if task == nil {
			return func(next http.Handler) http.Handler { return next }
		}
		return task(iam.ActionTasksWrite, target)
	}
	// Acting on a documentation folder is also authorized on everything in it.
	tree := func(op httpmw.DocTreeOp) func(http.Handler) http.Handler {
		if docTree == nil {
			return func(next http.Handler) http.Handler { return next }
		}
		return docTree(op, "nodeId")
	}
	node := httpmw.FileURLNode("nodeId")
	parent := httpmw.FileBodyField("parent_id")
	upload := httpmw.FileBodyField("file_id")

	r.With(read, docsRead(httpmw.FileQueryParent)).Get("/nodes", h.List)
	r.With(read, docsRead(node)).Get("/nodes/{nodeId}", h.Get)
	r.With(read, docsRead(node)).Get("/nodes/{nodeId}/path", h.Path)
	r.With(read, docsRead(node)).Get("/nodes/{nodeId}/download-url", h.DownloadURL)
	r.With(read, tasksRead, docsRead(node)).Get("/nodes/{nodeId}/relations", h.Relations)
	r.With(read, docsRead(node)).Put("/nodes/{nodeId}/star", h.SetStarred)
	r.With(read, docsRead(node)).Post("/nodes/{nodeId}/open", h.RecordOpen)
	r.With(read).Get("/starred", h.ListStarred)
	r.With(read).Get("/recent", h.ListRecent)
	r.With(read).Get("/trash", h.ListTrash)

	r.With(write, docsWrite(parent), taskWrite(parent)).Post("/folders", h.CreateFolder)
	r.With(write, docsWrite(node, parent), taskWrite(node), tree(httpmw.DocTreeFileMove)).Patch("/nodes/{nodeId}", h.Update)
	r.With(write, docsWrite(node), taskWrite(node), tree(httpmw.DocTreeTrash)).Delete("/nodes/{nodeId}", h.Trash)
	r.With(write, docsWrite(node), taskWrite(node), tree(httpmw.DocTreeRestore)).Post("/nodes/{nodeId}/restore", h.Restore)
	r.With(write, docsWrite(node), taskWrite(node), tree(httpmw.DocTreePurge)).Delete("/nodes/{nodeId}/permanent", h.DeletePermanently)
	r.With(write, docsWrite(parent), taskWrite(parent)).Post("/uploads/initiate", h.InitiateUpload)
	r.With(write, docsWrite(upload), taskWrite(upload)).Post("/uploads/complete", h.CompleteUpload)
}

// mountInitiativeRoutes declares /initiatives. A link's path carries the
// project (and task) so that the router can require the caller to read what
// they link; removing a link needs initiatives:write alone, so an editor who
// lost access to a project can still clean up.
func mountInitiativeRoutes(r chi.Router, require guards, h *handler.InitiativeHandler) {
	read := require.Initiative(iam.ActionInitiativesRead)
	write := require.Initiative(iam.ActionInitiativesWrite)

	r.With(require.Global(iam.ActionInitiativesRead)).Get("/initiatives", h.List)
	r.With(require.Global(iam.ActionInitiativesWrite)).Post("/initiatives", h.Create)
	r.With(read).Get("/initiatives/{initiativeId}", h.Get)
	r.With(write).Patch("/initiatives/{initiativeId}", h.Update)
	r.With(write).Delete("/initiatives/{initiativeId}", h.Delete)

	r.With(write, require.Project(iam.ActionTasksRead)).
		Put("/initiatives/{initiativeId}/projects/{projectId}", h.AddProject)
	r.With(write).Delete("/initiatives/{initiativeId}/projects/{projectId}", h.RemoveProject)

	r.With(read).Get("/initiatives/{initiativeId}/tasks", h.ListTasks)
	r.With(write, require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).
		Put("/initiatives/{initiativeId}/projects/{projectId}/tasks/{taskId}", h.AddTask)
	r.With(write).Delete("/initiatives/{initiativeId}/tasks/{taskId}", h.RemoveTask)
}
