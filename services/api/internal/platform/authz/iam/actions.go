package iam

// Action is an IAM action name of the form "domain:verb". Statements may also
// use the wildcards "*" and "domain:*", which are not Actions themselves.
type Action string

// Built-in actions. Route gates, services and the plugin runtime refer to
// these; role policies name them as strings.
const (
	ActionUsersRead   Action = "users:read"
	ActionUsersWrite  Action = "users:write"
	ActionUsersDelete Action = "users:delete"

	// Service accounts: workspace-level non-human accounts with their own API
	// keys and roles. Managing a service account includes minting its keys, so
	// service_accounts:write is root-equivalent over what the account may do.
	ActionServiceAccountsRead  Action = "service_accounts:read"
	ActionServiceAccountsWrite Action = "service_accounts:write"

	// Roles: defining, reading and attaching roles (platform-wide and
	// project roles alike).
	ActionRolesRead   Action = "roles:read"
	ActionRolesWrite  Action = "roles:write"
	ActionRolesAssign Action = "roles:assign"

	ActionProjectsRead   Action = "projects:read"
	ActionProjectsWrite  Action = "projects:write"
	ActionProjectsCreate Action = "projects:create"
	ActionProjectsDelete Action = "projects:delete"
	// ActionProjectsImport gates importing a project from another tool,
	// which creates a new project: its routes require projects:create too.
	ActionProjectsImport Action = "projects:import"

	ActionProjectMembersRead  Action = "project.members:read"
	ActionProjectMembersWrite Action = "project.members:write"

	// ActionProjectActivitiesRead gates the project-wide activity log.
	ActionProjectActivitiesRead Action = "project.activities:read"
	// ActionProjectExport gates exporting a project's data.
	ActionProjectExport Action = "project:export"

	ActionTasksRead  Action = "tasks:read"
	ActionTasksWrite Action = "tasks:write"
	// ActionTasksDelete gates deleting tasks, one or in bulk. It is separate
	// from write so a role can file and edit tasks without being able to
	// remove them and their history.
	ActionTasksDelete Action = "tasks:delete"
	// ActionTasksComment gates adding a comment to a task, and editing and
	// deleting one's own. It is separate from write so a role can discuss
	// tasks it may not edit.
	ActionTasksComment Action = "tasks:comment"

	// Project task schema: redefining task types, statuses and custom fields
	// (distinct from editing task content, which is tasks:write).
	ActionProjectSettingsTaskTypesWrite    Action = "project.settings.task_types:write"
	ActionProjectSettingsTaskStatusesWrite Action = "project.settings.task_statuses:write"
	ActionProjectSettingsCustomFieldsWrite Action = "project.settings.custom_fields:write"

	ActionSprintsRead  Action = "sprints:read"
	ActionSprintsWrite Action = "sprints:write"
	ActionViewsRead    Action = "views:read"
	ActionViewsWrite   Action = "views:write"
	ActionDocsRead     Action = "docs:read"
	ActionDocsWrite    Action = "docs:write"
	// ActionDocsDelete gates deleting documents and documentation folders, for
	// good or into the trash. Write does not include it, and of the built-in
	// project roles only Admin has it.
	ActionDocsDelete Action = "docs:delete"
	// ActionDocsLock lets a caller unlock a locked managed copy, and edit one,
	// whoever locked it. The account that locked it can do both without it.
	ActionDocsLock Action = "docs:lock"

	// Files: the Drive-style file manager. Read covers browsing, previewing
	// and downloading; write covers uploading, creating folders, renaming,
	// moving, trashing and restoring. The general (workspace) scope is checked
	// on the platform root "file/*"; a project's files on the project.
	ActionFilesRead  Action = "files:read"
	ActionFilesWrite Action = "files:write"

	ActionAgentsRead         Action = "agents:read"
	ActionAgentsWrite        Action = "agents:write"
	ActionConversationsRead  Action = "conversations:read"
	ActionConversationsWrite Action = "conversations:write"

	// Environments: Connect (an interactive shell / SSH key) is a separate
	// capability from configuring the environment (Write).
	ActionEnvironmentsRead    Action = "environments:read"
	ActionEnvironmentsWrite   Action = "environments:write"
	ActionEnvironmentsConnect Action = "environments:connect"

	ActionWorkflowsRead  Action = "workflows:read"
	ActionWorkflowsWrite Action = "workflows:write"

	ActionAnnotationsRead    Action = "annotations:read"
	ActionAnnotationsWrite   Action = "annotations:write"
	ActionAnnotationsResolve Action = "annotations:resolve"

	// Initiatives: workspace-level outcomes that link work from several
	// projects. Write covers create, edit, delete and linking. They grant
	// nothing on the linked work itself: each project's own permissions still
	// decide what of it a caller sees.
	ActionInitiativesRead  Action = "initiatives:read"
	ActionInitiativesWrite Action = "initiatives:write"

	// Project groups: a workspace-level name projects are filed under. Read
	// covers a group in which the caller sees no project; write covers create,
	// rename and delete. Neither grants anything on the projects in the group.
	// Putting a project into a group is projects:create on "project_group/<id>".
	ActionProjectGroupsRead  Action = "project_groups:read"
	ActionProjectGroupsWrite Action = "project_groups:write"

	ActionSettingsWrite Action = "settings:write"
	// ActionSettingsSSOWrite is root-equivalent: a provider that links
	// accounts by email signs in as any account with a matching email.
	ActionSettingsSSOWrite Action = "settings.sso:write"
	// ActionSettingsSecurityWrite is root-equivalent too: it sets the login
	// policy (MFA requirement, IP allow-lists) and can reset another
	// account's MFA or allow-list, which removes the protection on it. It
	// shares the "sso" platform root so no wildcard grant over "settings"
	// carries it.
	ActionSettingsSecurityWrite Action = "settings.security:write"

	ActionPluginsRead  Action = "plugins:read"
	ActionPluginsWrite Action = "plugins:write"

	// Git: the repositories a project linked through a Git provider plugin.
	// Write covers linking and unlinking and minting a credential that can
	// push; Read covers listing and minting a read-only credential.
	ActionGitRead  Action = "git:read"
	ActionGitWrite Action = "git:write"
	// ActionGitApprove gates approving a change request. It is separate from
	// write so a role can comment and request changes without being able to
	// satisfy a required review.
	ActionGitApprove Action = "git:approve"
	// ActionGitMerge gates merging a change request; off in every default role.
	ActionGitMerge Action = "git:merge"

	// ActionGitConnectionsManage gates creating and deleting the connections
	// (GitHub Apps, access tokens) that belong to one project. Workspace
	// connections are governed by ActionGitIdentitiesManage instead.
	ActionGitConnectionsManage Action = "git.connections:manage"

	// ActionGitIdentitiesManage gates the instance's bot identities on Git
	// platforms: creating them (which creates an app/bot on the platform),
	// listing and deleting them. It is a workspace-level privilege: an
	// identity can act on every repository it is installed on.
	ActionGitIdentitiesManage Action = "git.identities:manage"
)

// BuiltinActions returns every built-in action, in declaration order.
func BuiltinActions() []Action {
	return []Action{
		ActionUsersRead, ActionUsersWrite, ActionUsersDelete,
		ActionServiceAccountsRead, ActionServiceAccountsWrite,
		ActionRolesRead, ActionRolesWrite, ActionRolesAssign,
		ActionProjectsRead, ActionProjectsWrite, ActionProjectsCreate, ActionProjectsDelete, ActionProjectsImport,
		ActionProjectMembersRead, ActionProjectMembersWrite,
		ActionProjectActivitiesRead, ActionProjectExport,
		ActionTasksRead, ActionTasksWrite, ActionTasksDelete, ActionTasksComment,
		ActionProjectSettingsTaskTypesWrite, ActionProjectSettingsTaskStatusesWrite, ActionProjectSettingsCustomFieldsWrite,
		ActionSprintsRead, ActionSprintsWrite, ActionViewsRead, ActionViewsWrite, ActionDocsRead, ActionDocsWrite, ActionDocsDelete, ActionDocsLock, ActionFilesRead, ActionFilesWrite,
		ActionAgentsRead, ActionAgentsWrite, ActionConversationsRead, ActionConversationsWrite,
		ActionEnvironmentsRead, ActionEnvironmentsWrite, ActionEnvironmentsConnect,
		ActionWorkflowsRead, ActionWorkflowsWrite,
		ActionAnnotationsRead, ActionAnnotationsWrite, ActionAnnotationsResolve,
		ActionInitiativesRead, ActionInitiativesWrite,
		ActionProjectGroupsRead, ActionProjectGroupsWrite,
		ActionSettingsWrite, ActionSettingsSSOWrite, ActionSettingsSecurityWrite, ActionPluginsRead, ActionPluginsWrite,
		ActionGitRead, ActionGitWrite, ActionGitApprove, ActionGitMerge, ActionGitConnectionsManage, ActionGitIdentitiesManage,
	}
}

var builtinSet = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, a := range BuiltinActions() {
		m[string(a)] = struct{}{}
	}
	return m
}()

// IsBuiltinAction reports whether action is one of the host's own actions. Any
// other action belongs to a plugin (it declares it in its manifest).
func IsBuiltinAction(action string) bool {
	_, ok := builtinSet[action]
	return ok
}

// PluginProjectResource names a plugin inside a project:
// "project/<projectID>/plugin/<pluginID>". A plugin's own actions are checked
// on it, so a role can grant a plugin's permissions in one project only.
func PluginProjectResource(projectID, pluginID string) string {
	return "project/" + projectID + "/plugin/" + pluginID
}
