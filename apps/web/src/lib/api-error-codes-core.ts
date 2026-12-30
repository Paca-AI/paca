export const coreApiErrorCodes = {
	// Authentication / token errors.
	InvalidCredentials: "AUTH_INVALID_CREDENTIALS",
	MissingToken: "AUTH_MISSING_TOKEN",
	TokenInvalid: "AUTH_TOKEN_INVALID",
	Unauthenticated: "AUTH_UNAUTHENTICATED",
	TooManyRequests: "TOO_MANY_REQUESTS",

	// Second factor / login restriction errors.
	MfaRequired: "AUTH_MFA_REQUIRED",
	MfaInvalidCode: "AUTH_MFA_INVALID_CODE",
	MfaSetupRequired: "AUTH_MFA_SETUP_REQUIRED",
	IpNotAllowed: "AUTH_IP_NOT_ALLOWED",
	MfaAlreadyEnabled: "MFA_ALREADY_ENABLED",
	MfaUnavailable: "MFA_UNAVAILABLE",
	PasskeyInvalid: "PASSKEY_INVALID",
	PasskeyLimit: "PASSKEY_LIMIT",
	InvalidCidr: "INVALID_CIDR",
	SelfLockout: "SELF_LOCKOUT",
	PasswordLoginDisabled: "AUTH_PASSWORD_LOGIN_DISABLED",
	SsoOnlyNoProvider: "SSO_ONLY_NO_PROVIDER",

	// Password / session gate errors.
	PasswordChangeRequired: "AUTH_PASSWORD_CHANGE_REQUIRED",

	// Role domain errors (platform and project roles alike).
	RoleNotFound: "ROLE_NOT_FOUND",
	RoleNameTaken: "ROLE_NAME_TAKEN",
	RoleNameInvalid: "ROLE_NAME_INVALID",
	RolePolicyInvalid: "ROLE_POLICY_INVALID",
	RoleIsSystem: "ROLE_IS_SYSTEM",
	RoleIsDefault: "ROLE_IS_DEFAULT",
	RoleLastFullAccess: "ROLE_LAST_FULL_ACCESS",
	RoleNotAttachable: "ROLE_NOT_ATTACHABLE",
	RoleNoDefault: "ROLE_NO_DEFAULT",
	RoleRequired: "ROLE_REQUIRED",

	// Service account domain errors.
	ServiceAccountNotFound: "SERVICE_ACCOUNT_NOT_FOUND",
	ServiceAccountNameInvalid: "SERVICE_ACCOUNT_NAME_INVALID",
	ServiceAccountDescriptionTooLong: "SERVICE_ACCOUNT_DESCRIPTION_TOO_LONG",

	// API key errors.
	APIKeyNameInvalid: "API_KEY_NAME_INVALID",
	APIKeyNameTooLong: "API_KEY_NAME_TOO_LONG",

	// Git integration errors.
	GitNotFound: "GIT_NOT_FOUND",
	GitAlreadyLinked: "GIT_ALREADY_LINKED",
	GitIdentityExists: "GIT_IDENTITY_EXISTS",
	GitIdentityRequired: "GIT_IDENTITY_REQUIRED",
	GitAccessNotGranted: "GIT_ACCESS_NOT_GRANTED",
	GitRepositoryNotVisible: "GIT_REPOSITORY_NOT_VISIBLE",
	GitNoIdentity: "GIT_NO_IDENTITY",
	GitSetupInvalid: "GIT_SETUP_INVALID",
	GitPublicURLRequired: "GIT_PUBLIC_URL_REQUIRED",
	GitProviderUnavailable: "GIT_PROVIDER_UNAVAILABLE",
	GitProviderRejected: "GIT_PROVIDER_REJECTED",
	GitDescriptionTooLong: "GIT_DESCRIPTION_TOO_LONG",

	// User domain errors.
	UserNotFound: "USER_NOT_FOUND",
	UsernameTaken: "USER_USERNAME_TAKEN",
	EmailTaken: "USER_EMAIL_TAKEN",
	InvalidCurrentPassword: "USER_INVALID_CURRENT_PASSWORD",
	PasswordSetTokenInvalid: "USER_PASSWORD_SET_TOKEN_INVALID",
	Forbidden: "FORBIDDEN",

	// Global role domain errors.

	// SSO provider errors.
	SSOProviderNotFound: "SSO_PROVIDER_NOT_FOUND",
	SSOProviderSlugTaken: "SSO_PROVIDER_SLUG_TAKEN",
	SSOProviderInvalid: "SSO_PROVIDER_INVALID",
	SSOClientSecretReentryRequired: "SSO_CLIENT_SECRET_REENTRY_REQUIRED",
	SSODiscoveryFailed: "SSO_DISCOVERY_FAILED",

	// Project domain errors.
	ProjectNotFound: "PROJECT_NOT_FOUND",

	// Project group domain errors.
	ProjectGroupNotFound: "PROJECT_GROUP_NOT_FOUND",
	ProjectGroupNameInvalid: "PROJECT_GROUP_NAME_INVALID",
	ProjectGroupHasMembers: "PROJECT_GROUP_HAS_MEMBERS",
	ProjectMemberFromGroup: "PROJECT_MEMBER_FROM_GROUP",
	RoleUsedByProjectGroup: "ROLE_USED_BY_PROJECT_GROUP",

	// Initiative domain errors.
	InitiativeNotFound: "INITIATIVE_NOT_FOUND",
	ProjectNameTaken: "PROJECT_NAME_TAKEN",
	ProjectNameInvalid: "PROJECT_NAME_INVALID",
	ProjectJevApiKeyReentryRequired: "PROJECT_JEV_API_KEY_REENTRY_REQUIRED",
	ProjectPrefixTaken: "PROJECT_PREFIX_TAKEN",
	ProjectPrefixInvalid: "PROJECT_PREFIX_INVALID",
	// A validated key of the project's settings (such as pages.hidden) has the
	// wrong shape or value.
	ProjectSettingsInvalid: "PROJECT_SETTINGS_INVALID",
	ProjectMemberNotFound: "PROJECT_MEMBER_NOT_FOUND",
	ProjectMemberAlreadyAdded: "PROJECT_MEMBER_ALREADY_ADDED",
	// Only global-scope agents can be invited into a project.
	ProjectAgentNotInvitable: "PROJECT_AGENT_NOT_INVITABLE",
	// The caller holds the permission but is not an active member of the
	// project, and the action records a member identity (chat sessions,
	// conversations, assignees).
	ProjectMembershipRequired: "PROJECT_MEMBERSHIP_REQUIRED",

	// Task type domain errors.
	TaskTypeNotFound: "TASK_TYPE_NOT_FOUND",
	TaskTypeNameInvalid: "TASK_TYPE_NAME_INVALID",
	TaskTypeIsSystem: "TASK_TYPE_IS_SYSTEM",
	TaskTypeNameReserved: "TASK_TYPE_NAME_RESERVED",
	TaskTypeIsDefault: "TASK_TYPE_IS_DEFAULT",

	// Task status domain errors.
	TaskStatusNotFound: "TASK_STATUS_NOT_FOUND",
	TaskStatusNameInvalid: "TASK_STATUS_NAME_INVALID",
	TaskStatusCategoryInvalid: "TASK_STATUS_CATEGORY_INVALID",
	TaskStatusReorderInvalid: "TASK_STATUS_REORDER_INVALID",
	// Delete blocked because an automation node still references this status.
	TaskStatusInUseByAutomation: "TASK_STATUS_IN_USE_BY_AUTOMATION",
	TaskStatusIsDefault: "TASK_STATUS_IS_DEFAULT",

	// Task domain errors.
	TaskNotFound: "TASK_NOT_FOUND",
	TaskTitleInvalid: "TASK_TITLE_INVALID",

	// Task link domain errors.
	TaskLinkNotFound: "TASK_LINK_NOT_FOUND",
	TaskLinkSelf: "TASK_LINK_CANNOT_LINK_TO_SELF",
	TaskLinkAlreadyExists: "TASK_LINK_ALREADY_EXISTS",
	TaskLinkCrossProject: "TASK_LINK_CROSS_PROJECT",
	// A blocks link that would close a dependency loop.
	TaskLinkCycle: "TASK_LINK_CYCLE",
	// Completing a task while tasks that block it are open, in a project with
	// settings.enforce_blocking_links on. error_details.blocking_task_numbers
	// is a comma-separated list such as "12,15".
	TaskBlockedByOpenTasks: "TASK_BLOCKED_BY_OPEN_TASKS",

	// Custom field domain errors.
	CustomFieldNotFound: "CUSTOM_FIELD_NOT_FOUND",
	CustomFieldKeyInvalid: "CUSTOM_FIELD_KEY_INVALID",
	CustomFieldKeyTaken: "CUSTOM_FIELD_KEY_TAKEN",
	CustomFieldTypeInvalid: "CUSTOM_FIELD_TYPE_INVALID",
	CustomFieldNameInvalid: "CUSTOM_FIELD_NAME_INVALID",

	// Sprint domain errors.
	SprintAlreadyComplete: "SPRINT_ALREADY_COMPLETE",

	// Board view domain errors.
	ViewIsLastView: "VIEW_IS_LAST_VIEW",
	ViewReorderInvalid: "VIEW_REORDER_INVALID",

	// Document domain errors.
	DocTitleInvalid: "DOC_TITLE_INVALID",
	/** The note view already has its document (a view holds one). */
	DocNoteViewTaken: "DOC_NOTE_VIEW_TAKEN",
	DocFolderNameInvalid: "DOC_FOLDER_NAME_INVALID",
	DocFolderSelfParent: "DOC_FOLDER_SELF_PARENT",
	DocFolderCycle: "DOC_FOLDER_CYCLE",
	DocLocked: "DOC_LOCKED",

	// Annotation domain errors.
	AnnotationBodyEmpty: "ANNOTATION_BODY_EMPTY",
	AnnotationAlreadyHasTask: "ANNOTATION_ALREADY_HAS_TASK",
	AnnotationTaskCreationInProgress: "ANNOTATION_TASK_CREATION_IN_PROGRESS",

	// Attachment domain errors.
	AttachmentNotFound: "ATTACHMENT_NOT_FOUND",
	AttachmentInvalid: "ATTACHMENT_INVALID",

	// File manager errors.
	FileNodeNotFound: "FILE_NODE_NOT_FOUND",
	FileNameInvalid: "FILE_NAME_INVALID",
	FileNodeLocked: "FILE_NODE_LOCKED",
	FileNotFolder: "FILE_NOT_FOLDER",
	FileNotFile: "FILE_NOT_FILE",
	FileMoveIntoSelf: "FILE_MOVE_INTO_SELF",
	FileNodeTrashed: "FILE_NODE_TRASHED",
	FileNodeNotTrashed: "FILE_NODE_NOT_TRASHED",
	FileFolderNotEmpty: "FILE_FOLDER_NOT_EMPTY",
	FileUploadIncomplete: "FILE_UPLOAD_INCOMPLETE",
	FileTooLarge: "FILE_TOO_LARGE",
	FileTypeInvalid: "FILE_TYPE_INVALID",

	// GitHub integration errors.
	GitHubIntegrationNotFound: "GITHUB_INTEGRATION_NOT_FOUND",
	GitHubRepositoryNotFound: "GITHUB_REPOSITORY_NOT_FOUND",
	GitHubPRNotFound: "GITHUB_PR_NOT_FOUND",
	GitHubPRLinkNotFound: "GITHUB_PR_LINK_NOT_FOUND",
	GitHubPRAlreadyLinked: "GITHUB_PR_ALREADY_LINKED",
	GitHubInvalidToken: "GITHUB_INVALID_TOKEN",
	GitHubWebhookURLRequired: "GITHUB_WEBHOOK_URL_REQUIRED",
	GitHubRepoNotAccessible: "GITHUB_REPO_NOT_ACCESSIBLE",
	GitHubRepoAlreadyLinked: "GITHUB_REPO_ALREADY_LINKED",
	GitHubWebhookCreationFailed: "GITHUB_WEBHOOK_CREATION_FAILED",
	GitHubWebhookURLNotPublic: "GITHUB_WEBHOOK_URL_NOT_PUBLIC",
	GitHubBranchAlreadyLinked: "GITHUB_BRANCH_ALREADY_LINKED",
	GitHubTokenInsufficientPermissions: "GITHUB_TOKEN_INSUFFICIENT_PERMISSIONS",

	// Plugin domain errors.
	PluginNotFound: "PLUGIN_NOT_FOUND",
	PluginOutboundHostNotFound: "PLUGIN_OUTBOUND_HOST_NOT_FOUND",
	PluginNameTaken: "PLUGIN_NAME_TAKEN",
	PluginPermissionApprovalRequired: "PLUGIN_PERMISSION_APPROVAL_REQUIRED",
	PluginAlreadyUpToDate: "PLUGIN_ALREADY_UP_TO_DATE",
	PluginDowngradeNotAllowed: "PLUGIN_DOWNGRADE_NOT_ALLOWED",
	PluginIncompatibleHostVersion: "PLUGIN_INCOMPATIBLE_HOST_VERSION",
} as const;
