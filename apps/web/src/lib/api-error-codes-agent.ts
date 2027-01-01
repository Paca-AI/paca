export const agentApiErrorCodes = {
	// Agent domain errors.
	// Sent from agent create/update when the requested handle is already
	// used by another agent (handles are unique, like a username). See
	// create-agent-dialog.tsx's createError.
	AgentHandleTaken: "AGENT_HANDLE_TAKEN",
	// Sent from agent create/update when default_environment_id/
	// default_folder_id no longer resolve (e.g. deleted between load and
	// submit) — see create-agent-dialog.tsx's createError and
	// agent-detail.tsx's OverviewTab.
	AgentDefaultEnvironmentInvalid: "AGENT_DEFAULT_ENVIRONMENT_INVALID",
	AgentDefaultFolderInvalid: "AGENT_DEFAULT_FOLDER_INVALID",
	// A provider_cli agent has no usable default environment, so a chat turn
	// can't start: see conversation-to-thread-messages.ts.
	AgentDefaultEnvironmentRequiredForCLIProvider:
		"AGENT_DEFAULT_ENVIRONMENT_REQUIRED_FOR_CLI_PROVIDER",
	// Sent when inviting or running a global agent in a project its own
	// allowlist excludes — see allowed-projects-field.tsx.
	AgentProjectNotAllowed: "AGENT_PROJECT_NOT_ALLOWED",
	// Sent from AddSkill when the skill name collides with one of Paca's own
	// internal scaffolding names, or is malformed ("."/".."/contains a path
	// separator) — see agent-detail.tsx's AddSkillDialog.
	AgentSkillNameReserved: "AGENT_SKILL_NAME_RESERVED",
	AgentSkillNameInvalid: "AGENT_SKILL_NAME_INVALID",
	// Sent from AddEnvVar when the key is already set on this agent, or
	// collides with a name reserved for the sandbox itself — see
	// agent-detail.tsx's AddEnvVarDialog.
	AgentEnvVarKeyTaken: "AGENT_ENV_VAR_KEY_TAKEN",
	AgentEnvVarKeyReserved: "AGENT_ENV_VAR_KEY_RESERVED",
	AgentApiKeyReentryRequired: "AGENT_API_KEY_REENTRY_REQUIRED",
	AgentEnvVarRedirectsApiKey: "AGENT_ENV_VAR_REDIRECTS_API_KEY",
	// Sent from UpdateMCPServer when the URL, command or arguments change while
	// a stored header or env value is kept — see edit-mcp-server-dialog.tsx.
	AgentMCPSecretsReentryRequired: "AGENT_MCP_SECRETS_REENTRY_REQUIRED",
	// Sent when granting access to a member who already holds a grant for
	// this agent (usually a stale member picker) — see agent-detail.tsx's
	// AccessTab.
	AgentAccessGrantExists: "AGENT_ACCESS_GRANT_EXISTS",
	// Agent hook configuration errors — see agent hook CRUD routes.
	AgentHookNotFound: "AGENT_HOOK_NOT_FOUND",
	AgentHookCommandRequired: "AGENT_HOOK_COMMAND_REQUIRED",
	AgentHookEventInvalid: "AGENT_HOOK_EVENT_INVALID",
	AgentHookTimeoutInvalid: "AGENT_HOOK_TIMEOUT_INVALID",
	AgentHookOnErrorInvalid: "AGENT_HOOK_ON_ERROR_INVALID",
	AgentHookPositionInvalid: "AGENT_HOOK_POSITION_INVALID",
	AgentHookBlockingInvalid: "AGENT_HOOK_BLOCKING_INVALID",
	AgentHookNotSupportedForAgentType: "AGENT_HOOK_NOT_SUPPORTED_FOR_AGENT_TYPE",
	// Sent instead of dispatching a new chat turn when the agent is already
	// at parallelism_limit running conversations and the request didn't opt
	// into on_busy: "queue" | "force" — error_details carries "running"/
	// "limit" (see getApiErrorDetails). See agent-busy-dialog.tsx.
	AgentParallelismLimitReached: "AGENT_PARALLELISM_LIMIT_REACHED",
	// Sent instead of dispatching a new chat turn when another conversation
	// — from any agent, not just this one — is already running in the same
	// environment folder (an explicit environment/folder override, or two
	// agents sharing one default environment, can both cross agent
	// boundaries the parallelism_limit check above never sees). Carries
	// error_details.environment_id. See agent-busy-dialog.tsx — same
	// on_busy=queue|force retry as AgentParallelismLimitReached, just a
	// different reason for being busy.
	AgentEnvironmentFolderBusy: "AGENT_ENVIRONMENT_FOLDER_BUSY",
	// Returned from create/update agent when parallelism_limit > 1 is
	// requested for an agent that can't safely run more than one
	// conversation at once (an ACP-type agent, or one attached to a shared
	// default_environment_id) — see agent-detail.tsx's requiresSerialDispatch,
	// which keeps the field disabled in that case so this should be
	// unreachable from the UI in practice.
	AgentParallelismLimitUnsupported: "AGENT_PARALLELISM_LIMIT_UNSUPPORTED",
	// Returned when on_busy is set to anything other than "", "queue", or
	// "force" — should be unreachable from the UI in practice, since
	// agent-busy-dialog.tsx/useAgentBusyPrompt only ever sends one of those
	// three values.
	AgentOnBusyInvalid: "AGENT_ON_BUSY_INVALID",
	// Sent instead of dispatching a chat turn when the agent itself is
	// access_mode=restricted and the caller holds no grant for it. See
	// conversation-to-thread-messages.ts's chatSessionAccessDeniedKey.
	// Environment domain errors (static environments — see
	// docs/ai-agent/environment-management.md).
	// Sent instead of dispatching a chat turn when the environment the
	// conversation would attach to (explicit override, or the agent's own
	// DefaultEnvironmentID) is access_mode=restricted and the caller holds
	// no grant for it — a separate resource from the agent above, so a
	// separate code/remedy ("ask for environment access", not agent
	// access). See conversation-to-thread-messages.ts's
	// chatSessionAccessDeniedKey.
	EnvironmentNameInvalid: "ENVIRONMENT_NAME_INVALID",
	// Project export errors — see export-api.ts and ExportSettings.tsx.
	ProjectExportNotFound: "PROJECT_EXPORT_NOT_FOUND",
	// Sent from POST /exports when one is already queued/running.
	ProjectExportInProgress: "PROJECT_EXPORT_IN_PROGRESS",
	ProjectExportNotReady: "PROJECT_EXPORT_NOT_READY",
	ProjectExportExpired: "PROJECT_EXPORT_EXPIRED",
	// Project import errors — see import-api.ts and the Jira import wizard.
	ProjectImportNotFound: "PROJECT_IMPORT_NOT_FOUND",
	ProjectImportNotRetryable: "PROJECT_IMPORT_NOT_RETRYABLE",
	// Sent when the server has no ENCRYPTION_KEY to keep credentials with.
	ProjectImportUnavailable: "PROJECT_IMPORT_UNAVAILABLE",
	// Errors from the source tool: the site, the credentials, the project, or
	// the tool being unreachable.
	ImportSourceInvalid: "IMPORT_SOURCE_INVALID",
	ImportSourceUnauthorized: "IMPORT_SOURCE_UNAUTHORIZED",
	ImportSourceNotFound: "IMPORT_SOURCE_NOT_FOUND",
	ImportSourceUnavailable: "IMPORT_SOURCE_UNAVAILABLE",

	// Sent from start/stop/restart when the environment is already
	// mid-transition — see environment-detail.tsx's header actions and
	// RestartEnvironmentDialog, and environment-connect.tsx's
	// WebAppConnectTab.
	EnvironmentBusy: "ENVIRONMENT_BUSY",
	EnvironmentCPULimitInvalid: "ENVIRONMENT_CPU_LIMIT_INVALID",
	EnvironmentMemoryLimitInvalid: "ENVIRONMENT_MEMORY_LIMIT_INVALID",
	EnvironmentResourceLimitExceeded: "ENVIRONMENT_RESOURCE_LIMIT_EXCEEDED",
	EnvironmentImageNotAllowed: "ENVIRONMENT_IMAGE_NOT_ALLOWED",
	// Sent from AddFolder — see folder-create-dialog.tsx.
	EnvironmentFolderPathTaken: "ENVIRONMENT_FOLDER_PATH_TAKEN",
	EnvironmentFolderPathInvalid: "ENVIRONMENT_FOLDER_PATH_INVALID",
	// Sent from AddSSHKey — see environment-connect.tsx's AddSSHKeyDialog.
	EnvironmentSSHKeyInvalid: "ENVIRONMENT_SSH_KEY_INVALID",
	EnvironmentSSHKeyFingerprintTaken: "ENVIRONMENT_SSH_KEY_FINGERPRINT_TAKEN",
	// Sent from AddPortForward — see environment-detail.tsx's
	// AddPortForwardDialog.
	EnvironmentPortForwardContainerPortInvalid:
		"ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_INVALID",
	EnvironmentPortForwardContainerPortTaken:
		"ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_TAKEN",
	// Sent when granting access to a member who already holds a grant for
	// this environment (usually a stale member picker) — see
	// environment-detail.tsx's AccessTab.
	EnvironmentAccessGrantExists: "ENVIRONMENT_ACCESS_GRANT_EXISTS",

	// Generic / request errors.
	BadRequest: "BAD_REQUEST",
	UnsupportedMediaType: "UNSUPPORTED_MEDIA_TYPE",
	InternalError: "INTERNAL_ERROR",
} as const;
