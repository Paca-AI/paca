// Package apierr defines machine-readable error codes used in API error
// responses. Clients should switch on Code values rather than HTTP status
// codes or human-readable messages, because messages are subject to change.
package apierr

// Code is a stable, machine-readable string that identifies a specific error
// condition. Codes are grouped by domain prefix (e.g. AUTH_, USER_).
type Code string

const (
	// CodeInvalidCredentials represents invalid authentication credentials.
	CodeInvalidCredentials Code = "AUTH_INVALID_CREDENTIALS"
	// CodeMissingToken represents a missing authentication token.
	CodeMissingToken Code = "AUTH_MISSING_TOKEN"
	// CodeTokenInvalid represents an invalid authentication token.
	CodeTokenInvalid Code = "AUTH_TOKEN_INVALID"
	// CodeUnauthenticated represents an unauthenticated request.
	CodeUnauthenticated Code = "AUTH_UNAUTHENTICATED"

	// CodeMFARequired means the account has MFA enabled and the login carried
	// no second factor; retry with "otp" set.
	CodeMFARequired Code = "AUTH_MFA_REQUIRED"
	// CodeMFAInvalidCode means the TOTP or recovery code was wrong or reused.
	CodeMFAInvalidCode Code = "AUTH_MFA_INVALID_CODE"
	// CodeMFASetupRequired means policy requires MFA for this account and it
	// has not enrolled; it must enroll before it can sign in.
	CodeMFASetupRequired Code = "AUTH_MFA_SETUP_REQUIRED"
	// CodeIPNotAllowed means the login came from outside an IP allow-list.
	CodeIPNotAllowed Code = "AUTH_IP_NOT_ALLOWED"
	// CodeMFAAlreadyEnabled means enrollment was started on an enrolled account.
	CodeMFAAlreadyEnabled Code = "MFA_ALREADY_ENABLED"
	// CodeMFANotEnabled means the operation needs MFA to be enabled.
	CodeMFANotEnabled Code = "MFA_NOT_ENABLED"
	// CodeEncryptionNotConfigured means the request holds a secret and the
	// server cannot encrypt it (ENCRYPTION_KEY unset).
	CodeEncryptionNotConfigured Code = "ENCRYPTION_NOT_CONFIGURED"
	// CodeAutomationSecretsReentryRequired means a call_api URL change without
	// the stored header values and body.
	CodeAutomationSecretsReentryRequired Code = "AUTOMATION_SECRETS_REENTRY_REQUIRED"
	// CodeMFAUnavailable means the server cannot store TOTP secrets
	// (ENCRYPTION_KEY unset).
	CodeMFAUnavailable Code = "MFA_UNAVAILABLE"
	// CodePasskeyInvalid means a passkey registration did not verify.
	CodePasskeyInvalid Code = "PASSKEY_INVALID"
	// CodePasskeyLimit means the account already has the most passkeys allowed.
	CodePasskeyLimit Code = "PASSKEY_LIMIT"
	// CodePasskeyNotFound means the account has no passkey with that id.
	CodePasskeyNotFound Code = "PASSKEY_NOT_FOUND"
	// CodeSessionNotFound means the account has no live session with that id.
	CodeSessionNotFound Code = "SESSION_NOT_FOUND"
	// CodeInvalidCIDR means an allow-list entry is not an IP or CIDR.
	CodeInvalidCIDR Code = "INVALID_CIDR"
	// CodeSelfLockout means the saved allow-list would exclude the admin saving it.
	CodeSelfLockout Code = "SELF_LOCKOUT"
	// CodePasswordLoginDisabled means the instance is SSO-only and the account
	// is not the default super admin: it signs in through SSO, and its
	// password can be neither used nor set.
	CodePasswordLoginDisabled Code = "AUTH_PASSWORD_LOGIN_DISABLED"
	// CodeSSOOnlyNoProvider means SSO-only mode was turned on with no SSO
	// provider enabled.
	CodeSSOOnlyNoProvider Code = "SSO_ONLY_NO_PROVIDER"

	// CodeServiceAccountNotFound represents a service account that was not found.
	CodeServiceAccountNotFound Code = "SERVICE_ACCOUNT_NOT_FOUND"
	// CodeServiceAccountNameInvalid indicates a service account name is empty or too long.
	CodeServiceAccountNameInvalid Code = "SERVICE_ACCOUNT_NAME_INVALID"
	// CodeServiceAccountDescriptionTooLong indicates a service account description is too long.
	CodeServiceAccountDescriptionTooLong Code = "SERVICE_ACCOUNT_DESCRIPTION_TOO_LONG"

	// CodeUserNotFound represents a user that was not found.
	CodeUserNotFound Code = "USER_NOT_FOUND"
	// CodeUserInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeUserInvalidCursor Code = "USER_INVALID_CURSOR"
	// CodeUsernameTaken represents a username that is already taken.
	CodeUsernameTaken Code = "USER_USERNAME_TAKEN"
	// CodeEmailTaken represents an email that is already taken.
	CodeEmailTaken Code = "USER_EMAIL_TAKEN"
	// CodeForbidden represents a forbidden action.
	CodeForbidden Code = "FORBIDDEN"
	// CodeBadRequest represents a bad request.
	CodeBadRequest Code = "BAD_REQUEST"
	// CodeUnsupportedMediaType represents a request body sent with a content
	// type the endpoint does not accept.
	CodeUnsupportedMediaType Code = "UNSUPPORTED_MEDIA_TYPE"
	// CodeTooManyRequests indicates the client exceeded a rate limit.
	CodeTooManyRequests Code = "TOO_MANY_REQUESTS"
	// CodeInternalError represents an internal server error.
	CodeInternalError Code = "INTERNAL_ERROR"
	// CodePasswordChangeRequired indicates the user must change their password
	// before accessing any other endpoint.
	CodePasswordChangeRequired Code = "AUTH_PASSWORD_CHANGE_REQUIRED"
	// CodeInvalidCurrentPassword indicates the supplied current password is wrong.
	CodeInvalidCurrentPassword Code = "USER_INVALID_CURRENT_PASSWORD"
	// CodePasswordSetTokenInvalid indicates the password-set token is
	// unknown, expired, or already used.
	CodePasswordSetTokenInvalid Code = "USER_PASSWORD_SET_TOKEN_INVALID"

	// CodeSSOProviderNotFound indicates no (enabled) SSO provider matches.
	CodeSSOProviderNotFound Code = "SSO_PROVIDER_NOT_FOUND"
	// CodeSSOProviderSlugTaken indicates another SSO provider uses the slug.
	CodeSSOProviderSlugTaken Code = "SSO_PROVIDER_SLUG_TAKEN"
	// CodeSSOProviderInvalid indicates an invalid SSO provider configuration.
	CodeSSOProviderInvalid Code = "SSO_PROVIDER_INVALID"
	// CodeSSODiscoveryFailed indicates the issuer's OIDC discovery document
	// could not be fetched.
	CodeSSODiscoveryFailed Code = "SSO_DISCOVERY_FAILED"

	// CodeProjectNotFound indicates the requested project does not exist.
	CodeProjectNotFound Code = "PROJECT_NOT_FOUND"
	// CodeProjectNameTaken indicates the project name is already in use.
	CodeProjectNameTaken Code = "PROJECT_NAME_TAKEN"
	// CodeProjectNameInvalid indicates the project name is empty or invalid.
	CodeProjectNameInvalid Code = "PROJECT_NAME_INVALID"
	// CodeProjectPrefixTaken indicates another active project uses the prefix.
	CodeProjectPrefixTaken Code = "PROJECT_PREFIX_TAKEN"
	// CodeProjectPrefixInvalid indicates the task ID prefix is not valid.
	CodeProjectPrefixInvalid Code = "PROJECT_PREFIX_INVALID"
	// CodeProjectSettingsInvalid indicates a validated key of the project's
	// settings (such as pages.hidden) has the wrong shape or value.
	CodeProjectSettingsInvalid Code = "PROJECT_SETTINGS_INVALID"

	// CodeProjectMemberNotFound indicates the membership record was not found.
	CodeProjectMemberNotFound Code = "PROJECT_MEMBER_NOT_FOUND"
	// CodeProjectMemberAlreadyAdded indicates the user is already a member of the project.
	CodeProjectMemberAlreadyAdded Code = "PROJECT_MEMBER_ALREADY_ADDED"
	// CodeProjectMemberFromGroup indicates an attempt to remove a member who has access through the project's group.
	CodeProjectMemberFromGroup Code = "PROJECT_MEMBER_FROM_GROUP"
	// CodeProjectAgentNotInvitable indicates only global-scope agents can be
	// invited into a project; a project-scoped agent already belongs to one.
	CodeProjectAgentNotInvitable Code = "PROJECT_AGENT_NOT_INVITABLE"
	// CodeProjectMembershipRequired means the caller holds the action's
	// permission (e.g. through a workspace-wide role) but has no active
	// project_members row, and the action needs that membership as an
	// identity: agent chat sessions, conversations and task assignees all
	// store a member id, not an account id. Unlike PROJECT_MEMBER_NOT_FOUND,
	// nothing was looked up by id — the caller is simply not a member of the
	// project it is acting in.
	CodeProjectMembershipRequired Code = "PROJECT_MEMBERSHIP_REQUIRED"

	// CodeInitiativeNotFound indicates the requested initiative does not exist.
	CodeInitiativeNotFound Code = "INITIATIVE_NOT_FOUND"
	// CodeInitiativeTitleInvalid indicates an empty or too long initiative title.
	CodeInitiativeTitleInvalid Code = "INITIATIVE_TITLE_INVALID"
	// CodeInitiativeStatusInvalid indicates an unknown initiative status.
	CodeInitiativeStatusInvalid Code = "INITIATIVE_STATUS_INVALID"
	// CodeInitiativeDatesInvalid indicates a start date after the target date.
	CodeInitiativeDatesInvalid Code = "INITIATIVE_DATES_INVALID"

	// CodeProjectGroupNotFound indicates the requested project group does not exist.
	CodeProjectGroupNotFound Code = "PROJECT_GROUP_NOT_FOUND"
	// CodeProjectGroupNameInvalid indicates an empty or too long project group name.
	CodeProjectGroupNameInvalid Code = "PROJECT_GROUP_NAME_INVALID"
	// CodeProjectGroupHasMembers indicates an attempt to delete a project group that people are still in.
	CodeProjectGroupHasMembers Code = "PROJECT_GROUP_HAS_MEMBERS"

	// CodeTaskNotFound indicates the requested task does not exist.
	CodeTaskNotFound Code = "TASK_NOT_FOUND"
	// CodeTaskTitleInvalid indicates an empty or invalid task title.
	CodeTaskTitleInvalid Code = "TASK_TITLE_INVALID"
	// CodeEpicCannotHaveParent indicates an attempt to set a parent on an epic task.
	CodeEpicCannotHaveParent Code = "TASK_EPIC_CANNOT_HAVE_PARENT"
	// CodeTaskCannotBeOwnParent indicates an attempt to set a task as its own parent.
	CodeTaskCannotBeOwnParent Code = "TASK_CANNOT_BE_OWN_PARENT"
	// CodeTaskParentCycleDetected indicates the requested parent assignment would create a cycle.
	CodeTaskParentCycleDetected Code = "TASK_PARENT_CYCLE_DETECTED"
	// CodeTaskParentNotInProject indicates the requested parent is not a task of the same project.
	CodeTaskParentNotInProject Code = "TASK_PARENT_NOT_IN_PROJECT"
	// CodeTaskRefNotInProject indicates a sprint, task type or assignee is not part of the task's project.
	CodeTaskRefNotInProject Code = "TASK_REFERENCE_NOT_IN_PROJECT"
	// CodeTaskAssignmentModeInvalid indicates an invalid assignment_mode value.
	CodeTaskAssignmentModeInvalid Code = "TASK_ASSIGNMENT_MODE_INVALID"

	// CodeTaskTypeNotFound indicates the requested task type does not exist.
	CodeTaskTypeNotFound Code = "TASK_TYPE_NOT_FOUND"
	// CodeTaskTypeNameInvalid indicates an empty or invalid task type name.
	CodeTaskTypeNameInvalid Code = "TASK_TYPE_NAME_INVALID"
	// CodeTaskTypeIsSystem indicates an attempt to modify a system task type.
	CodeTaskTypeIsSystem Code = "TASK_TYPE_IS_SYSTEM"
	// CodeTaskTypeNameReserved indicates an attempt to use a reserved system type name.
	CodeTaskTypeNameReserved Code = "TASK_TYPE_NAME_RESERVED"
	// CodeTaskTypeIsDefault indicates an attempt to delete the project's default task type.
	CodeTaskTypeIsDefault Code = "TASK_TYPE_IS_DEFAULT"

	// CodeTaskStatusNotFound indicates the requested task status does not exist.
	CodeTaskStatusNotFound Code = "TASK_STATUS_NOT_FOUND"
	// CodeTaskStatusNameInvalid indicates an empty or invalid task status name.
	CodeTaskStatusNameInvalid Code = "TASK_STATUS_NAME_INVALID"
	// CodeTaskStatusCategoryInvalid indicates an invalid status category value.
	CodeTaskStatusCategoryInvalid Code = "TASK_STATUS_CATEGORY_INVALID"
	// CodeTaskStatusReorderInvalid indicates the provided status IDs do not match the project's statuses.
	CodeTaskStatusReorderInvalid Code = "TASK_STATUS_REORDER_INVALID"
	// CodeTaskStatusInUseByAutomation indicates the status is still referenced by an automation.
	CodeTaskStatusInUseByAutomation Code = "TASK_STATUS_IN_USE_BY_AUTOMATION"
	// CodeTaskStatusIsDefault indicates an attempt to delete the project's default task status.
	CodeTaskStatusIsDefault Code = "TASK_STATUS_IS_DEFAULT"

	// CodeVersionConflict means an If-Match precondition failed: the row was
	// changed since the version the caller named (HTTP 412).
	CodeVersionConflict Code = "VERSION_CONFLICT"

	// CodeSprintNotFound indicates the requested sprint does not exist.
	CodeSprintNotFound Code = "SPRINT_NOT_FOUND"
	// CodeSprintNameInvalid indicates an empty or invalid sprint name.
	CodeSprintNameInvalid Code = "SPRINT_NAME_INVALID"
	// CodeSprintStatusInvalid indicates an invalid sprint status value.
	CodeSprintStatusInvalid Code = "SPRINT_STATUS_INVALID"
	// CodeSprintDateRangeInvalid indicates a sprint end date before its start date.
	CodeSprintDateRangeInvalid Code = "SPRINT_DATE_RANGE_INVALID"
	// CodeSprintAlreadyComplete indicates the sprint is already completed.
	CodeSprintAlreadyComplete Code = "SPRINT_ALREADY_COMPLETE"

	// CodeViewNotFound indicates the requested sprint view does not exist.
	CodeViewNotFound Code = "VIEW_NOT_FOUND"
	// CodeViewNameInvalid indicates an empty or invalid view name.
	CodeViewNameInvalid Code = "VIEW_NAME_INVALID"
	// CodeViewTypeInvalid indicates an invalid view type value.
	CodeViewTypeInvalid Code = "VIEW_TYPE_INVALID"
	// CodeViewIsLastView indicates the view cannot be deleted because it is the last remaining view.
	CodeViewIsLastView Code = "VIEW_IS_LAST_VIEW"
	// CodeViewReorderInvalid indicates the provided view IDs do not match the interaction's views.
	CodeViewReorderInvalid Code = "VIEW_REORDER_INVALID"
	// CodeViewPluginConfigRequired indicates a view_type "plugin" was saved without a plugin_id/plugin_component pair.
	CodeViewPluginConfigRequired Code = "VIEW_PLUGIN_CONFIG_REQUIRED"
	// CodeViewNoteTypeChange indicates an update tried to turn a note view
	// into another type, or another view into a note view.
	CodeViewNoteTypeChange Code = "VIEW_NOTE_TYPE_CHANGE"

	// CodeCustomFieldNotFound indicates the requested custom field definition does not exist.
	CodeCustomFieldNotFound Code = "CUSTOM_FIELD_NOT_FOUND"
	// CodeCustomFieldKeyInvalid indicates an empty or invalid field key.
	CodeCustomFieldKeyInvalid Code = "CUSTOM_FIELD_KEY_INVALID"
	// CodeCustomFieldKeyTaken indicates the field key is already in use within the project.
	CodeCustomFieldKeyTaken Code = "CUSTOM_FIELD_KEY_TAKEN"
	// CodeCustomFieldTypeInvalid indicates an invalid field type value.
	CodeCustomFieldTypeInvalid Code = "CUSTOM_FIELD_TYPE_INVALID"
	// CodeCustomFieldNameInvalid indicates an empty or invalid display name.
	CodeCustomFieldNameInvalid Code = "CUSTOM_FIELD_NAME_INVALID"

	// File manager (Drive-style folders and files).

	// CodeFileNodeNotFound indicates the file or folder does not exist (or is in another scope).
	CodeFileNodeNotFound Code = "FILE_NODE_NOT_FOUND"
	// CodeFileNameInvalid indicates an empty, too long or malformed file or folder name.
	CodeFileNameInvalid Code = "FILE_NAME_INVALID"
	// CodeFileNodeLocked indicates the item is managed by Paca (a default folder) and cannot be changed.
	CodeFileNodeLocked Code = "FILE_NODE_LOCKED"
	// CodeFileNotFolder indicates a folder was required.
	CodeFileNotFolder Code = "FILE_NOT_FOLDER"
	// CodeFileNotFile indicates a file was required.
	CodeFileNotFile Code = "FILE_NOT_FILE"
	// CodeFileMoveIntoSelf indicates a folder was moved into itself or a descendant.
	CodeFileMoveIntoSelf Code = "FILE_MOVE_INTO_SELF"
	// CodeFileNodeTrashed indicates the item is in the trash.
	CodeFileNodeTrashed Code = "FILE_NODE_TRASHED"
	// CodeFileNodeNotTrashed indicates the item is not in the trash.
	CodeFileNodeNotTrashed Code = "FILE_NODE_NOT_TRASHED"
	// CodeFileFolderNotEmpty indicates a folder of a task still has files and was not deleted with force.
	CodeFileFolderNotEmpty Code = "FILE_FOLDER_NOT_EMPTY"
	// CodeFileUploadIncomplete indicates the file's upload never finished.
	CodeFileUploadIncomplete Code = "FILE_UPLOAD_INCOMPLETE"
	// CodeFileTooLarge indicates the file exceeds the maximum upload size.
	CodeFileTooLarge Code = "FILE_TOO_LARGE"
	// CodeFileTypeInvalid indicates an unknown type filter.
	CodeFileTypeInvalid Code = "FILE_TYPE_INVALID"

	// CodeFileNotFound indicates the requested file record does not exist.
	CodeFileNotFound Code = "FILE_NOT_FOUND"
	// CodeAttachmentNotFound indicates the requested task attachment does not exist.
	CodeAttachmentNotFound Code = "ATTACHMENT_NOT_FOUND"
	// CodeUploadNotPending indicates the file is not in the pending upload state.
	CodeUploadNotPending Code = "ATTACHMENT_UPLOAD_NOT_PENDING"
	// CodeAttachmentInvalid indicates invalid input for creating an attachment.
	CodeAttachmentInvalid Code = "ATTACHMENT_INVALID"
	// CodeAttachmentTooLarge indicates the attachment exceeds the size that can be read inline.
	CodeAttachmentTooLarge Code = "ATTACHMENT_TOO_LARGE"
	// CodeMultipartUploadIDRequired indicates that a multipart upload_id was not provided.
	CodeMultipartUploadIDRequired Code = "ATTACHMENT_MULTIPART_UPLOAD_ID_REQUIRED"
	// CodeNotMultipartUpload indicates that an upload_id was provided for a non-multipart file.
	CodeNotMultipartUpload Code = "ATTACHMENT_NOT_MULTIPART_UPLOAD"
	// CodeUploadIDMismatch indicates that the provided upload_id does not match the stored one.
	CodeUploadIDMismatch Code = "ATTACHMENT_UPLOAD_ID_MISMATCH"
	// CodeMultipartPartsEmpty indicates that no parts were provided for a multipart complete request.
	CodeMultipartPartsEmpty Code = "ATTACHMENT_MULTIPART_PARTS_EMPTY"

	// CodeActivityNotFound indicates the requested activity entry does not exist.
	CodeActivityNotFound Code = "ACTIVITY_NOT_FOUND"
	// CodeActivityForbidden indicates the caller is not the author of the comment.
	CodeActivityForbidden Code = "ACTIVITY_FORBIDDEN"
	// CodeActivityNotAComment indicates the entry is system-generated and cannot be edited.
	CodeActivityNotAComment Code = "ACTIVITY_NOT_A_COMMENT"
	// CodeCommentContentInvalid indicates an empty or invalid comment content.
	CodeCommentContentInvalid Code = "ACTIVITY_COMMENT_CONTENT_INVALID"
	// CodeCommentActorUnidentified indicates the caller is the built-in system
	// actor, so there is no project member identity to attribute the comment to.
	CodeCommentActorUnidentified Code = "ACTIVITY_COMMENT_ACTOR_UNIDENTIFIED"

	// --- Task link errors ------------------------------------------------

	// CodeTaskLinkNotFound indicates the requested task link does not exist.
	CodeTaskLinkNotFound Code = "TASK_LINK_NOT_FOUND"
	// CodeTaskLinkSelf indicates an attempt to link a task to itself.
	CodeTaskLinkSelf Code = "TASK_LINK_CANNOT_LINK_TO_SELF"
	// CodeTaskLinkCycle indicates a blocks link would create a dependency cycle.
	CodeTaskLinkCycle Code = "TASK_LINK_CYCLE"
	// CodeTaskBlockedByOpenTasks indicates a task cannot move to a done status
	// while tasks that block it are open (project setting enforce_blocking_links).
	CodeTaskBlockedByOpenTasks Code = "TASK_BLOCKED_BY_OPEN_TASKS"
	// CodeTaskLinkDuplicate indicates the relationship already exists.
	CodeTaskLinkDuplicate Code = "TASK_LINK_ALREADY_EXISTS"
	// CodeTaskLinkCrossProject indicates an attempt to link tasks from different projects.
	CodeTaskLinkCrossProject Code = "TASK_LINK_CROSS_PROJECT"

	// --- Document errors --------------------------------------------------

	// CodeDocNotFound indicates the requested document does not exist.
	CodeDocNotFound Code = "DOC_NOT_FOUND"
	// CodeDocTitleInvalid indicates an empty or invalid document title.
	CodeDocTitleInvalid Code = "DOC_TITLE_INVALID"
	// CodeDocLocked indicates the document is a locked managed copy: its
	// content and title change only through a push from its repository.
	CodeDocLocked Code = "DOC_LOCKED"
	// CodeDocLockForbidden indicates the document is locked and the caller is
	// neither the user who locked it nor holds docs:lock. details.locked_by
	// names the locker.
	CodeDocLockForbidden Code = "DOC_LOCK_FORBIDDEN"
	// CodeDocLockNeedsSource indicates a lock was asked for on a document
	// that is not a managed copy (it has no source).
	CodeDocLockNeedsSource Code = "DOC_LOCK_NEEDS_SOURCE"
	// CodeDocNoteViewInvalid indicates a note was created in a view that is
	// not a note view of the project.
	CodeDocNoteViewInvalid Code = "DOC_NOTE_VIEW_INVALID"
	// CodeDocNoteViewTaken indicates the note view already has its document;
	// a note view holds exactly one.
	CodeDocNoteViewTaken Code = "DOC_NOTE_VIEW_TAKEN"
	// CodeDocNoteInFolder indicates a write would put a note (a document of a
	// note view) in a folder.
	CodeDocNoteInFolder Code = "DOC_NOTE_IN_FOLDER"
	// CodeDocPathInvalid indicates a document path with no title (empty, or
	// only slashes and spaces) or one that is too long.
	CodeDocPathInvalid Code = "DOC_PATH_INVALID"
	// CodeDocPathIsFolder indicates a document path whose last segment names
	// a folder.
	CodeDocPathIsFolder Code = "DOC_PATH_IS_FOLDER"
	// CodeDocPathChanged indicates a by-path write kept finding the path
	// changed by other writers while it wrote; the request can be retried.
	CodeDocPathChanged Code = "DOC_PATH_CHANGED"
	// CodeDocSourceInvalid indicates a source without a repository or path,
	// or with a field over 500 characters.
	CodeDocSourceInvalid Code = "DOC_SOURCE_INVALID"
	// CodeDocNoteInvalid indicates a write's note, client label or task
	// reference is longer than its limit.
	CodeDocNoteInvalid Code = "DOC_NOTE_INVALID"
	// CodeDocFolderNotFound indicates the requested document folder does not exist.
	CodeDocFolderNotFound Code = "DOC_FOLDER_NOT_FOUND"
	// CodeDocFolderNameInvalid indicates an empty or invalid folder name.
	CodeDocFolderNameInvalid Code = "DOC_FOLDER_NAME_INVALID"
	// CodeDocFolderNotInProject indicates the folder does not belong to the project.
	CodeDocFolderNotInProject Code = "DOC_FOLDER_NOT_IN_PROJECT"
	// CodeDocFolderSelfParent indicates a folder cannot be set as its own parent.
	CodeDocFolderSelfParent Code = "DOC_FOLDER_SELF_PARENT"
	// CodeDocFolderCycle indicates a move would put a folder inside its own subtree.
	CodeDocFolderCycle Code = "DOC_FOLDER_CYCLE"
	// CodeDocSnapshotNotFound indicates the requested snapshot does not exist.
	CodeDocSnapshotNotFound Code = "DOC_SNAPSHOT_NOT_FOUND"
	// CodeDocActivityNotFound indicates the requested doc activity does not exist.
	CodeDocActivityNotFound Code = "DOC_ACTIVITY_NOT_FOUND"
	// CodeDocActivityForbidden indicates the caller is not the author of the comment.
	CodeDocActivityForbidden Code = "DOC_ACTIVITY_FORBIDDEN"
	// CodeDocActivityNotAComment indicates the entry cannot be edited as a comment.
	CodeDocActivityNotAComment Code = "DOC_ACTIVITY_NOT_A_COMMENT"
	// CodeDocCommentContentInvalid indicates an empty or invalid comment content.
	CodeDocCommentContentInvalid Code = "DOC_COMMENT_CONTENT_INVALID"
	// CodeDocCommentActorUnidentified indicates the caller is the built-in
	// system actor, so there is no project member identity to attribute the
	// comment to.
	CodeDocCommentActorUnidentified Code = "DOC_COMMENT_ACTOR_UNIDENTIFIED"

	// CodeNotificationNotFound indicates the requested notification does not exist
	// or does not belong to the authenticated user.
	CodeNotificationNotFound Code = "NOTIFICATION_NOT_FOUND"
	// CodeNotificationInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeNotificationInvalidCursor Code = "NOTIFICATION_INVALID_CURSOR"

	// CodeGitHubIntegrationNotFound indicates the project has no GitHub integration configured.
	CodeGitHubIntegrationNotFound Code = "GITHUB_INTEGRATION_NOT_FOUND"
	// CodeGitHubRepositoryNotFound indicates the project has no linked GitHub repository.
	CodeGitHubRepositoryNotFound Code = "GITHUB_REPOSITORY_NOT_FOUND"
	// CodeGitHubPRNotFound indicates the pull request does not exist.
	CodeGitHubPRNotFound Code = "GITHUB_PR_NOT_FOUND"
	// CodeGitHubPRLinkNotFound indicates the task-PR link does not exist.
	CodeGitHubPRLinkNotFound Code = "GITHUB_PR_LINK_NOT_FOUND"
	// CodeGitHubPRAlreadyLinked indicates the pull request is already linked to the task.
	CodeGitHubPRAlreadyLinked Code = "GITHUB_PR_ALREADY_LINKED"
	// CodeGitHubInvalidToken indicates the GitHub personal access token was rejected.
	CodeGitHubInvalidToken Code = "GITHUB_INVALID_TOKEN"
	// CodeGitHubWebhookURLRequired indicates the service has no public webhook URL configured.
	CodeGitHubWebhookURLRequired Code = "GITHUB_WEBHOOK_URL_REQUIRED"
	// CodeGitHubRepoNotAccessible indicates the GitHub repository was not found
	// or the PAT does not have access.
	CodeGitHubRepoNotAccessible Code = "GITHUB_REPO_NOT_ACCESSIBLE"
	// CodeGitHubRepoAlreadyLinked indicates the repository is already linked
	// to the project.
	CodeGitHubRepoAlreadyLinked Code = "GITHUB_REPO_ALREADY_LINKED"
	// CodeGitHubWebhookCreationFailed indicates that creating a webhook on the
	// GitHub repository failed.
	CodeGitHubWebhookCreationFailed Code = "GITHUB_WEBHOOK_CREATION_FAILED"
	// CodeGitHubWebhookURLNotPublic indicates the configured webhook URL is not
	// reachable from the public internet (e.g. localhost).
	CodeGitHubWebhookURLNotPublic Code = "GITHUB_WEBHOOK_URL_NOT_PUBLIC"
	// CodeGitHubBranchAlreadyLinked indicates the branch is already linked to the task.
	CodeGitHubBranchAlreadyLinked Code = "GITHUB_BRANCH_ALREADY_LINKED"
	// CodeGitHubTokenInsufficientPermissions indicates the PAT does not have the
	// required permissions to perform the GitHub API operation (e.g. creating a branch).
	CodeGitHubTokenInsufficientPermissions Code = "GITHUB_TOKEN_INSUFFICIENT_PERMISSIONS"

	// CodeAPIKeyNotFound indicates the requested API key was not found.
	CodeAPIKeyNotFound Code = "API_KEY_NOT_FOUND"
	// CodeAPIKeyRevoked indicates the API key has been revoked.
	CodeAPIKeyRevoked Code = "API_KEY_REVOKED"
	// CodeAPIKeyExpired indicates the API key has expired.
	CodeAPIKeyExpired Code = "API_KEY_EXPIRED"
	// CodeAPIKeyNameInvalid indicates an empty or invalid API key name.
	CodeAPIKeyNameInvalid Code = "API_KEY_NAME_INVALID"
	// CodeAPIKeyNameTooLong indicates the API key name exceeds the maximum length.
	CodeAPIKeyNameTooLong Code = "API_KEY_NAME_TOO_LONG"

	// CodePluginNotFound indicates the requested plugin does not exist.
	CodePluginNotFound Code = "PLUGIN_NOT_FOUND"
	// CodePluginOutboundHostNotFound indicates the plugin has no record of the outbound host.
	CodePluginOutboundHostNotFound Code = "PLUGIN_OUTBOUND_HOST_NOT_FOUND"
	// CodePluginNameTaken indicates a plugin with the same reverse-DNS name is already installed.
	CodePluginNameTaken Code = "PLUGIN_NAME_TAKEN"
	// CodePluginPermissionApprovalRequired indicates the plugin manifest asks
	// for a restricted config key that no administrator has approved. The
	// details carry the keys, comma-separated, in config_keys.
	CodePluginPermissionApprovalRequired Code = "PLUGIN_PERMISSION_APPROVAL_REQUIRED"
	// CodePluginAlreadyUpToDate indicates the marketplace version matches the installed version.
	CodePluginAlreadyUpToDate Code = "PLUGIN_ALREADY_UP_TO_DATE"
	// CodePluginDowngradeNotAllowed indicates the marketplace version is older than the installed version.
	CodePluginDowngradeNotAllowed Code = "PLUGIN_DOWNGRADE_NOT_ALLOWED"
	// CodePluginIncompatibleHostVersion indicates the plugin manifest's
	// minCoreVersion is newer than the running Paca build.
	CodePluginIncompatibleHostVersion Code = "PLUGIN_INCOMPATIBLE_HOST_VERSION"
	// CodePayloadTooLarge indicates the request body exceeds the server's size limit.
	CodePayloadTooLarge Code = "PAYLOAD_TOO_LARGE"

	// --- Agent errors -------------------------------------------------------

	// CodeAgentNotFound indicates the requested agent does not exist.
	CodeAgentNotFound Code = "AGENT_NOT_FOUND"
	// CodeAgentProjectNotAllowed indicates the agent's project allowlist excludes the project.
	CodeAgentProjectNotAllowed Code = "AGENT_PROJECT_NOT_ALLOWED"
	// CodeAgentHandleTaken indicates the handle is already in use.
	CodeAgentHandleTaken Code = "AGENT_HANDLE_TAKEN"
	// CodeAgentHandleInvalid indicates the handle is empty or malformed.
	CodeAgentHandleInvalid Code = "AGENT_HANDLE_INVALID"
	// CodeAgentNameInvalid indicates the agent name is empty or invalid.
	CodeAgentNameInvalid Code = "AGENT_NAME_INVALID"
	// CodeAgentTypeNotFound indicates the requested agent type does not exist.
	CodeAgentTypeNotFound Code = "AGENT_TYPE_NOT_FOUND"
	// CodeAgentTypeInvalid indicates agent_type is not one of the supported values.
	CodeAgentTypeInvalid Code = "AGENT_TYPE_INVALID"
	// CodeAgentACPProviderInvalid indicates acp_provider is not one of the supported values.
	CodeAgentACPProviderInvalid Code = "AGENT_ACP_PROVIDER_INVALID"
	// CodeAgentFieldNotSupportedForType indicates an LLM-only field was set on an ACP or provider_cli agent.
	CodeAgentFieldNotSupportedForType Code = "AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE"
	// CodeAgentACPCommandRequired indicates acp_command is required for the given acp_provider.
	CodeAgentACPCommandRequired Code = "AGENT_ACP_COMMAND_REQUIRED"
	// CodeAgentACPModelInvalid indicates acp_model or acp_effort is too long or has control characters.
	CodeAgentACPModelInvalid Code = "AGENT_ACP_MODEL_INVALID"
	// CodeAgentMCPServerNotFound indicates the requested MCP server does not exist.
	CodeAgentMCPServerNotFound Code = "AGENT_MCP_SERVER_NOT_FOUND"
	// CodeAgentSkillNotFound indicates the requested skill does not exist.
	CodeAgentSkillNotFound Code = "AGENT_SKILL_NOT_FOUND"
	// CodeAgentSkillNameReserved indicates the skill name collides with a name reserved for internal agent scaffolding.
	CodeAgentSkillNameReserved Code = "AGENT_SKILL_NAME_RESERVED"
	// CodeAgentSkillNameInvalid indicates the skill name is empty, ".", "..", or
	// contains a path separator — any of which could escape the on-disk
	// directory a skill's SKILL.md is written under.
	CodeAgentSkillNameInvalid Code = "AGENT_SKILL_NAME_INVALID"
	// CodeAgentNotSupportedForACPAgent indicates an MCP server/skill/env var operation was attempted on an ACP-type agent.
	CodeAgentNotSupportedForACPAgent Code = "AGENT_NOT_SUPPORTED_FOR_ACP_AGENT"
	// CodeAgentHookNotFound indicates the requested agent hook does not exist.
	CodeAgentHookNotFound Code = "AGENT_HOOK_NOT_FOUND"
	// CodeAgentHookCommandRequired indicates a hook command is empty.
	CodeAgentHookCommandRequired Code = "AGENT_HOOK_COMMAND_REQUIRED"
	// CodeAgentHookEventInvalid indicates the hook event is not supported.
	CodeAgentHookEventInvalid Code = "AGENT_HOOK_EVENT_INVALID"
	// CodeAgentHookTimeoutInvalid indicates timeout_seconds is outside 1..60.
	CodeAgentHookTimeoutInvalid Code = "AGENT_HOOK_TIMEOUT_INVALID"
	// CodeAgentHookOnErrorInvalid indicates on_error is not open or closed.
	CodeAgentHookOnErrorInvalid Code = "AGENT_HOOK_ON_ERROR_INVALID"
	// CodeAgentHookPositionInvalid indicates position is negative.
	CodeAgentHookPositionInvalid Code = "AGENT_HOOK_POSITION_INVALID"
	// CodeAgentHookBlockingInvalid indicates blocking disagrees with the hook event.
	CodeAgentHookBlockingInvalid Code = "AGENT_HOOK_BLOCKING_INVALID"
	// CodeAgentHookNotSupportedForAgentType indicates hooks were configured on a non-llm agent.
	CodeAgentHookNotSupportedForAgentType Code = "AGENT_HOOK_NOT_SUPPORTED_FOR_AGENT_TYPE"
	// CodeAgentConversationNotFound indicates the requested conversation does not exist.
	CodeAgentConversationNotFound Code = "AGENT_CONVERSATION_NOT_FOUND"
	// CodeAgentConversationNotRunning indicates the conversation is not in a runnable state.
	CodeAgentConversationNotRunning Code = "AGENT_CONVERSATION_NOT_RUNNING"
	// CodeAgentConversationAlreadyStopped indicates the conversation is already stopped/finished.
	CodeAgentConversationAlreadyStopped Code = "AGENT_CONVERSATION_ALREADY_STOPPED"
	// CodeAgentPermissionRequestNotFound indicates the conversation has no such permission request.
	CodeAgentPermissionRequestNotFound Code = "AGENT_PERMISSION_REQUEST_NOT_FOUND"
	// CodeAgentPermissionRequestClosed indicates the permission request was already answered or cancelled.
	CodeAgentPermissionRequestClosed Code = "AGENT_PERMISSION_REQUEST_CLOSED"
	// CodeAgentPermissionOptionInvalid indicates the answer is not one of the options the agent offered.
	CodeAgentPermissionOptionInvalid Code = "AGENT_PERMISSION_OPTION_INVALID"
	// CodeAgentConversationBusy indicates a chat reply was sent while the agent is still responding to the previous one.
	CodeAgentConversationBusy Code = "AGENT_CONVERSATION_BUSY"
	// CodeAgentConversationNotRetryable indicates the conversation can't be
	// retried: a chat, one not failed/stopped, or one with no stored trigger.
	CodeAgentConversationNotRetryable Code = "AGENT_CONVERSATION_NOT_RETRYABLE"
	// CodeAgentConversationRetryInProgress indicates an earlier retry of the
	// conversation is still queued or running.
	CodeAgentConversationRetryInProgress Code = "AGENT_CONVERSATION_RETRY_IN_PROGRESS"
	// CodeAgentParallelismLimitReached indicates a new chat message would
	// exceed the agent's parallelism_limit of simultaneously running
	// conversations. Carries Details["running"]/["limit"] (see
	// apierr.NewWithDetails) so the client can show the current counts and
	// offer to queue the message or send it anyway (on_busy=queue|force).
	CodeAgentParallelismLimitReached Code = "AGENT_PARALLELISM_LIMIT_REACHED"
	// CodeAgentEnvironmentFolderBusy indicates a new chat message would
	// start a conversation in an environment folder another conversation
	// (from any agent) is already running in. Carries
	// Details["environment_id"] (see apierr.NewWithDetails) so the client
	// can offer to queue the message or send it anyway
	// (on_busy=queue|force) — same contract as CodeAgentParallelismLimitReached,
	// just a different reason for being busy.
	CodeAgentEnvironmentFolderBusy Code = "AGENT_ENVIRONMENT_FOLDER_BUSY"
	// CodeAgentOnBusyInvalid indicates on_busy was set to something other
	// than "", "queue", or "force".
	CodeAgentOnBusyInvalid Code = "AGENT_ON_BUSY_INVALID"
	// CodeAgentConversationInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeAgentConversationInvalidCursor Code = "AGENT_CONVERSATION_INVALID_CURSOR"
	// CodeAgentActivityInvalidCursor indicates a client-supplied activity feed pagination cursor failed to decode.
	CodeAgentActivityInvalidCursor Code = "AGENT_ACTIVITY_INVALID_CURSOR"
	// CodeAgentConversationEventInvalidCursor indicates a client-supplied conversation-events window cursor failed to decode.
	CodeAgentConversationEventInvalidCursor Code = "AGENT_CONVERSATION_EVENT_INVALID_CURSOR"
	// CodeAgentChatSessionNotFound indicates the requested chat session does not exist.
	CodeAgentChatSessionNotFound Code = "AGENT_CHAT_SESSION_NOT_FOUND"
	// CodeAgentEnvVarNotFound indicates the requested environment variable does not exist.
	CodeAgentEnvVarNotFound Code = "AGENT_ENV_VAR_NOT_FOUND"
	// CodeAgentEnvVarKeyTaken indicates the environment variable key is already in use on this agent.
	CodeAgentEnvVarKeyTaken Code = "AGENT_ENV_VAR_KEY_TAKEN"
	// CodeAgentEnvVarKeyInvalid indicates the environment variable key is malformed.
	CodeAgentEnvVarKeyInvalid Code = "AGENT_ENV_VAR_KEY_INVALID"
	// CodeAgentEnvVarKeyReserved indicates the environment variable key collides with an internal sandbox variable.
	CodeAgentEnvVarKeyReserved Code = "AGENT_ENV_VAR_KEY_RESERVED"
	// CodeAgentAPIKeyReentryRequired indicates a provider or base URL change without the stored API key.
	CodeAgentAPIKeyReentryRequired Code = "AGENT_API_KEY_REENTRY_REQUIRED"
	// CodeAgentEnvVarRedirectsAPIKey indicates a variable that would change where the stored API key is sent.
	CodeAgentEnvVarRedirectsAPIKey Code = "AGENT_ENV_VAR_REDIRECTS_API_KEY"
	// CodeAgentMCPSecretsReentryRequired indicates an MCP destination change without the stored values.
	CodeAgentMCPSecretsReentryRequired Code = "AGENT_MCP_SECRETS_REENTRY_REQUIRED"
	// CodeProjectJevAPIKeyReentryRequired indicates a Jev base URL change without the stored API key.
	CodeProjectJevAPIKeyReentryRequired Code = "PROJECT_JEV_API_KEY_REENTRY_REQUIRED"
	// CodeSSOClientSecretReentryRequired indicates an issuer URL change without the stored client secret.
	CodeSSOClientSecretReentryRequired Code = "SSO_CLIENT_SECRET_REENTRY_REQUIRED"
	// CodeAgentDefaultEnvironmentInvalid indicates default_environment_id does not
	// resolve to a static environment in the agent's own project, or was set on a
	// global-scope agent (which has no single project to default from).
	CodeAgentDefaultEnvironmentInvalid Code = "AGENT_DEFAULT_ENVIRONMENT_INVALID"
	// CodeAgentDefaultFolderInvalid indicates default_folder_id does not
	// resolve to a folder belonging to the agent's own
	// default_environment_id, was set without a default_environment_id
	// also set, or was set on a global-scope agent.
	CodeAgentDefaultFolderInvalid Code = "AGENT_DEFAULT_FOLDER_INVALID"
	// CodeAgentParallelismLimitUnsupported indicates parallelism_limit > 1
	// was requested for an agent that can't safely run more than one
	// conversation at once (an ACP-type agent, or one attached to a shared
	// default_environment_id) — see agentdom.ErrParallelismLimitRequiresIsolatedSandbox.
	CodeAgentParallelismLimitUnsupported Code = "AGENT_PARALLELISM_LIMIT_UNSUPPORTED"
	// CodeAgentCLIProviderInvalid indicates cli_provider is not one of the supported values.
	CodeAgentCLIProviderInvalid Code = "AGENT_CLI_PROVIDER_INVALID"
	// CodeAgentCLIAuthModeInvalid indicates cli_auth_mode is not one of the supported values.
	CodeAgentCLIAuthModeInvalid Code = "AGENT_CLI_AUTH_MODE_INVALID"
	// CodeAgentCLIProviderNoAPIKeyAuth indicates cli_auth_mode=api_key was requested for a
	// cli_provider with no known non-interactive API-key auth path.
	CodeAgentCLIProviderNoAPIKeyAuth Code = "AGENT_CLI_PROVIDER_NO_API_KEY_AUTH"
	// CodeAgentDefaultEnvironmentRequiredForCLIProvider indicates a provider_cli agent was
	// created/updated, or a conversation started for one, without a default_environment_id
	// resolving to a real environment.
	CodeAgentDefaultEnvironmentRequiredForCLIProvider Code = "AGENT_DEFAULT_ENVIRONMENT_REQUIRED_FOR_CLI_PROVIDER"
	// CodeAgentCLIProviderNotSupportedForGlobalAgents indicates agent_type=provider_cli was
	// requested for a global-scope agent.
	CodeAgentCLIProviderNotSupportedForGlobalAgents Code = "AGENT_CLI_PROVIDER_NOT_SUPPORTED_FOR_GLOBAL_AGENTS"
	// CodeAgentNotProviderCLI indicates VerifyCLILogin (or another provider_cli-only
	// operation) was called on an agent whose agent_type isn't provider_cli.
	CodeAgentNotProviderCLI Code = "AGENT_NOT_PROVIDER_CLI"

	// --- Git integration errors (see docs/ai-agent/git-agent-workflow.md) ---

	// CodeGitNotFound indicates the repository, identity or webhook endpoint does not exist.
	CodeGitNotFound Code = "GIT_NOT_FOUND"
	// CodeGitAlreadyLinked indicates the project already linked this repository.
	CodeGitAlreadyLinked Code = "GIT_ALREADY_LINKED"
	// CodeGitNoIdentity indicates no bot identity is set up that can act on the repository.
	CodeGitNoIdentity Code = "GIT_NO_IDENTITY"
	// CodeGitProviderUnavailable indicates the provider plugin is not installed, enabled or answering.
	CodeGitProviderUnavailable Code = "GIT_PROVIDER_UNAVAILABLE"
	// CodeGitRepositoryNotVisible indicates none of the connections offered can see the repository.
	CodeGitRepositoryNotVisible Code = "GIT_REPOSITORY_NOT_VISIBLE"
	// CodeGitAccessNotGranted indicates the identity cannot see the repository because it has not been
	// granted access to the repository's owner (for example the GitHub App is not installed there).
	CodeGitAccessNotGranted Code = "GIT_ACCESS_NOT_GRANTED"
	// CodeGitIdentityExists indicates the agent already has its own identity for the provider.
	CodeGitIdentityExists Code = "GIT_IDENTITY_EXISTS"
	// CodeGitIdentityRequired indicates several connections could serve the request and the caller must choose one.
	CodeGitIdentityRequired Code = "GIT_IDENTITY_REQUIRED"
	// CodeGitSetupInvalid indicates the identity-setup state is unknown, expired, already used or someone else's.
	CodeGitSetupInvalid Code = "GIT_SETUP_INVALID"
	// CodeGitPublicURLRequired indicates PUBLIC_URL is not configured, so webhook and redirect URLs cannot be built.
	CodeGitPublicURLRequired Code = "GIT_PUBLIC_URL_REQUIRED"
	// CodeGitDescriptionTooLong indicates a repository description is longer than allowed.
	CodeGitDescriptionTooLong Code = "GIT_DESCRIPTION_TOO_LONG"
	// CodeGitProviderRejected indicates the platform refused the request (the identity lacks access, a conflict).
	CodeGitProviderRejected Code = "GIT_PROVIDER_REJECTED"

	// --- Environment errors (static environments — see
	// docs/ai-agent/environment-management.md) --------------------------------

	// CodeEnvironmentNotFound indicates the requested environment does not exist.
	CodeEnvironmentNotFound Code = "ENVIRONMENT_NOT_FOUND"
	// CodeEnvironmentSlugTaken indicates the environment slug is already in use in this project.
	CodeEnvironmentSlugTaken Code = "ENVIRONMENT_SLUG_TAKEN"
	// CodeEnvironmentNameInvalid indicates the environment name is empty or invalid.
	CodeEnvironmentNameInvalid Code = "ENVIRONMENT_NAME_INVALID"
	// CodeEnvironmentNotRunning indicates an operation that requires a live
	// container (exec, terminal, heartbeat) targeted an environment that isn't
	// currently running.
	CodeEnvironmentNotRunning Code = "ENVIRONMENT_NOT_RUNNING"
	// CodeEnvironmentBusy indicates a start/stop/delete was requested while the
	// environment is already mid-transition.
	CodeEnvironmentBusy Code = "ENVIRONMENT_BUSY"
	// CodeEnvironmentCPULimitInvalid indicates the requested cpu_limit override
	// is unparseable or below the minimum (100m).
	CodeEnvironmentCPULimitInvalid Code = "ENVIRONMENT_CPU_LIMIT_INVALID"
	// CodeEnvironmentMemoryLimitInvalid indicates the requested memory_limit
	// override is unparseable or below the minimum (256Mi).
	CodeEnvironmentMemoryLimitInvalid Code = "ENVIRONMENT_MEMORY_LIMIT_INVALID"
	// CodeEnvironmentResourceLimitExceeded indicates a requested CPU, memory or
	// disk size is above the deployment's maximum.
	CodeEnvironmentResourceLimitExceeded Code = "ENVIRONMENT_RESOURCE_LIMIT_EXCEEDED"
	// CodeEnvironmentImageNotAllowed indicates the custom image is not in the
	// deployment's allowed image list.
	CodeEnvironmentImageNotAllowed Code = "ENVIRONMENT_IMAGE_NOT_ALLOWED"
	// CodeEnvironmentFolderNotFound indicates the requested environment folder does not exist.
	CodeEnvironmentFolderNotFound Code = "ENVIRONMENT_FOLDER_NOT_FOUND"
	// CodeEnvironmentFolderPathTaken indicates a folder with this path already exists in this environment.
	CodeEnvironmentFolderPathTaken Code = "ENVIRONMENT_FOLDER_PATH_TAKEN"
	// CodeEnvironmentFolderPathInvalid indicates the folder path is not an absolute path.
	CodeEnvironmentFolderPathInvalid Code = "ENVIRONMENT_FOLDER_PATH_INVALID"
	// CodeEnvironmentSSHKeyNotFound indicates the requested SSH key does not exist.
	CodeEnvironmentSSHKeyNotFound Code = "ENVIRONMENT_SSH_KEY_NOT_FOUND"
	// CodeEnvironmentSSHKeyInvalid indicates the supplied public key is not a valid SSH public key.
	CodeEnvironmentSSHKeyInvalid Code = "ENVIRONMENT_SSH_KEY_INVALID"
	// CodeEnvironmentSSHKeyFingerprintTaken indicates this public key is already registered on this environment.
	CodeEnvironmentSSHKeyFingerprintTaken Code = "ENVIRONMENT_SSH_KEY_FINGERPRINT_TAKEN"
	// CodeEnvironmentPortForwardNotFound indicates the requested port forward does not exist.
	CodeEnvironmentPortForwardNotFound Code = "ENVIRONMENT_PORT_FORWARD_NOT_FOUND"
	// CodeEnvironmentPortForwardContainerPortInvalid indicates the container port is not between 1 and 65535.
	CodeEnvironmentPortForwardContainerPortInvalid Code = "ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_INVALID"
	// CodeEnvironmentPortForwardContainerPortTaken indicates a port forward for this container port already exists on this environment.
	CodeEnvironmentPortForwardContainerPortTaken Code = "ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_TAKEN"

	// --- Project export errors -------------------------------------------------

	// CodeProjectExportNotFound indicates the requested project export does not exist.
	CodeProjectExportNotFound Code = "PROJECT_EXPORT_NOT_FOUND"
	// CodeProjectExportInProgress indicates an export is already queued or
	// running for the project, so a new one cannot be requested yet.
	CodeProjectExportInProgress Code = "PROJECT_EXPORT_IN_PROGRESS"
	// CodeProjectExportNotReady indicates the export has no downloadable file
	// (still running, or it failed).
	CodeProjectExportNotReady Code = "PROJECT_EXPORT_NOT_READY"
	// CodeProjectExportExpired indicates the export's file is past its
	// retention window and has been (or is about to be) removed.
	CodeProjectExportExpired Code = "PROJECT_EXPORT_EXPIRED"

	// --- Project import errors -------------------------------------------------

	// CodeProjectImportNotFound indicates the requested project import does not exist.
	CodeProjectImportNotFound Code = "PROJECT_IMPORT_NOT_FOUND"
	// CodeProjectImportNotRetryable indicates the import is not failed, or
	// no longer has the credentials to run again.
	CodeProjectImportNotRetryable Code = "PROJECT_IMPORT_NOT_RETRYABLE"
	// CodeProjectImportUnavailable indicates imports cannot run on this
	// instance: it has no encryption key to keep the source credentials with.
	CodeProjectImportUnavailable Code = "PROJECT_IMPORT_UNAVAILABLE"
	// CodeImportSourceInvalid indicates the source address is not one an
	// import can read from, such as a Jira site outside atlassian.net.
	CodeImportSourceInvalid Code = "IMPORT_SOURCE_INVALID"
	// CodeImportSourceUnauthorized indicates the source refused the
	// credentials, or the account may not read the project.
	CodeImportSourceUnauthorized Code = "IMPORT_SOURCE_UNAUTHORIZED"
	// CodeImportSourceNotFound indicates the source has no such project, or
	// the account cannot see it.
	CodeImportSourceNotFound Code = "IMPORT_SOURCE_NOT_FOUND"
	// CodeImportSourceUnavailable indicates the source could not be reached
	// or answered with an error.
	CodeImportSourceUnavailable Code = "IMPORT_SOURCE_UNAVAILABLE"

	// --- Automation errors -----------------------------------------------------

	// CodeAutomationNotFound indicates the requested automation does not exist.
	CodeAutomationNotFound Code = "AUTOMATION_NOT_FOUND"
	// CodeAutomationNameInvalid indicates an empty or invalid automation name.
	CodeAutomationNameInvalid Code = "AUTOMATION_NAME_INVALID"
	// CodeAutomationNodeNotFound indicates the requested node does not exist.
	CodeAutomationNodeNotFound Code = "AUTOMATION_NODE_NOT_FOUND"
	// CodeAutomationNodeInvalidKind indicates the node kind is not trigger/condition/action.
	CodeAutomationNodeInvalidKind Code = "AUTOMATION_NODE_INVALID_KIND"
	// CodeAutomationNodeInvalidType indicates the node type is not recognized for its kind.
	CodeAutomationNodeInvalidType Code = "AUTOMATION_NODE_INVALID_TYPE"
	// CodeAutomationNodeConfigInvalid indicates the node's config failed validation.
	CodeAutomationNodeConfigInvalid Code = "AUTOMATION_NODE_CONFIG_INVALID"
	// CodeAutomationNodeCrossProject indicates the node config references an entity outside the automation's project.
	CodeAutomationNodeCrossProject Code = "AUTOMATION_NODE_CROSS_PROJECT"
	// CodeAutomationEdgeNotFound indicates the requested edge does not exist.
	CodeAutomationEdgeNotFound Code = "AUTOMATION_EDGE_NOT_FOUND"
	// CodeAutomationRunNotFound indicates the requested run does not exist.
	CodeAutomationRunNotFound Code = "AUTOMATION_RUN_NOT_FOUND"
	// CodeAutomationEdgeSelfLoop indicates an attempt to link a node to itself.
	CodeAutomationEdgeSelfLoop Code = "AUTOMATION_EDGE_SELF_LOOP"
	// CodeAutomationEdgeCrossAutomation indicates source and target nodes belong to different automations.
	CodeAutomationEdgeCrossAutomation Code = "AUTOMATION_EDGE_CROSS_AUTOMATION"
	// CodeAutomationEdgeCycle indicates the edge would create a cycle in the graph.
	CodeAutomationEdgeCycle Code = "AUTOMATION_EDGE_CYCLE"
	// CodeAutomationEdgeIntoTrigger indicates an edge would target a trigger node.
	CodeAutomationEdgeIntoTrigger Code = "AUTOMATION_EDGE_INTO_TRIGGER"
	// CodeAutomationEdgeDuplicate indicates the edge already exists.
	CodeAutomationEdgeDuplicate Code = "AUTOMATION_EDGE_DUPLICATE"
	// CodeAutomationEdgeRequiresTargetTask indicates a task-less trigger (no
	// target_task_id) would reach a node that needs a task to run.
	CodeAutomationEdgeRequiresTargetTask Code = "AUTOMATION_EDGE_REQUIRES_TARGET_TASK"
	// CodeAutomationEdgeHandleRequired indicates an edge from a condition node is missing its branch handle.
	CodeAutomationEdgeHandleRequired Code = "AUTOMATION_EDGE_HANDLE_REQUIRED"
	// CodeAutomationEdgeHandleNotAllowed indicates an edge from a trigger/action node specified a branch handle.
	CodeAutomationEdgeHandleNotAllowed Code = "AUTOMATION_EDGE_HANDLE_NOT_ALLOWED"
	// CodeAutomationActivateNoTrigger indicates the automation has no trigger node.
	CodeAutomationActivateNoTrigger Code = "AUTOMATION_ACTIVATE_NO_TRIGGER"
	// CodeAutomationActivateNoAction indicates the automation has no action node, so activating it would never do anything.
	CodeAutomationActivateNoAction Code = "AUTOMATION_ACTIVATE_NO_ACTION"
	// CodeAutomationWebhookTokenInvalid indicates a webhook trigger POST presented a missing, wrong, or revoked token.
	CodeAutomationWebhookTokenInvalid Code = "AUTOMATION_WEBHOOK_TOKEN_INVALID"
	// CodeAutomationUpdateTaskSelfParent indicates an update_task node would set the triggered task as its own parent.
	CodeAutomationUpdateTaskSelfParent Code = "AUTOMATION_UPDATE_TASK_SELF_PARENT"

	// CodeAnnotationNotFound indicates the requested page annotation does not exist.
	CodeAnnotationNotFound Code = "ANNOTATION_NOT_FOUND"
	// CodeAnnotationBodyEmpty indicates a comment/reply body was empty.
	CodeAnnotationBodyEmpty Code = "ANNOTATION_BODY_EMPTY"
	// CodeAnnotationAlreadyHasTask indicates CreateTaskFromAnnotation was called on an annotation that already has a linked task.
	CodeAnnotationAlreadyHasTask Code = "ANNOTATION_ALREADY_HAS_TASK"
	// CodeAnnotationTaskCreationInProgress indicates another (or a very recent) call has already claimed this annotation for task creation.
	CodeAnnotationTaskCreationInProgress Code = "ANNOTATION_TASK_CREATION_IN_PROGRESS"
	// CodeAnnotationScreenshotNotUploaded indicates GetScreenshotURL was called on an annotation with no screenshot attached.
	CodeAnnotationScreenshotNotUploaded Code = "ANNOTATION_SCREENSHOT_NOT_UPLOADED"
	// CodeAnnotationScreenshotMismatch indicates the referenced file isn't a screenshot the caller uploaded for this annotation.
	CodeAnnotationScreenshotMismatch Code = "ANNOTATION_SCREENSHOT_MISMATCH"
	// CodePortForwardNotFound indicates no port forward matches the requested host port for a project the caller belongs to.
	CodePortForwardNotFound Code = "PORT_FORWARD_NOT_FOUND"

	// CodeRoleNotFound indicates the requested role does not exist (in the addressed scope).
	CodeRoleNotFound Code = "ROLE_NOT_FOUND"
	// CodeRoleNameTaken indicates another role in the same scope already has the name.
	CodeRoleNameTaken Code = "ROLE_NAME_TAKEN"
	// CodeRoleNameInvalid indicates an empty or over-long role name.
	CodeRoleNameInvalid Code = "ROLE_NAME_INVALID"
	// CodeRolePolicyInvalid indicates the policy document is not a valid IAM
	// policy; the response carries the problems as issues (path + message).
	CodeRolePolicyInvalid Code = "ROLE_POLICY_INVALID"
	// CodeRoleIsSystem indicates an attempt to edit or delete a system role.
	CodeRoleIsSystem Code = "ROLE_IS_SYSTEM"
	// CodeRoleIsDefault indicates an attempt to delete the default role.
	CodeRoleIsDefault Code = "ROLE_IS_DEFAULT"
	// CodeRoleUsedByProjectGroup indicates an attempt to delete a role that people hold through a project group.
	CodeRoleUsedByProjectGroup Code = "ROLE_USED_BY_PROJECT_GROUP"
	// CodeRoleLastAdmin indicates the change would leave no platform-wide
	// full-access ("*" on "*") attachment.
	CodeRoleLastAdmin Code = "ROLE_LAST_FULL_ACCESS"
	// CodeRoleNotAttachable indicates a role id is unknown or cannot be
	// attached in the requested scope.
	CodeRoleNotAttachable Code = "ROLE_NOT_ATTACHABLE"
	// CodeRoleNoDefault indicates no platform role is marked as the default,
	// so a new account has no role to start with.
	CodeRoleNoDefault Code = "ROLE_NO_DEFAULT"
	// CodeRoleRequired indicates a request that adds a project member or an
	// agent to a project named no role (role_ids is empty).
	CodeRoleRequired Code = "ROLE_REQUIRED"
)

// Error carries a machine-readable Code alongside a human-readable Message.
// It implements the error interface so it can propagate through service layers
// and be detected by the transport presenter.
type Error struct {
	Code    Code
	Message string
	// Details carries structured, non-localized values a client needs to
	// render its own translated message (e.g. version numbers, entity
	// names) — Message itself is English prose and not localized, so a
	// client that wants a translated string for its own locale should
	// prefer interpolating Details into a local string rather than
	// displaying Message directly. Nil when the code has nothing structured
	// to add beyond Message.
	Details map[string]string
	// Issues lists the individual problems of a request whose body failed
	// validation (each located by a path). Nil for every other error.
	Issues []Issue
}

// Issue is one located validation problem, e.g. Path "statements[0].actions[1]".
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// New returns a new *Error with the given code and message.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// NewWithDetails returns a new *Error carrying structured Details alongside
// the given code and message.
func NewWithDetails(code Code, message string, details map[string]string) *Error {
	return &Error{Code: code, Message: message, Details: details}
}

// NewWithIssues returns a new *Error carrying the individual validation
// problems alongside the given code and message.
func NewWithIssues(code Code, message string, issues []Issue) *Error {
	return &Error{Code: code, Message: message, Issues: issues}
}
