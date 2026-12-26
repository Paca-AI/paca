import {
	Bot,
	FolderKanban,
	Folders,
	GitBranch,
	KeyRound,
	type LucideIcon,
	Puzzle,
	Settings,
	Shield,
	Target,
	Users,
} from "lucide-react";

import type { PluginKnownPermission } from "@/lib/plugin-api";
import { CREATE_PROJECTS_IN_GROUPS, MANAGE_GROUP_MEMBERS } from "@/lib/policy";

export { toPluginKnownPermissions } from "@/lib/plugin-api";
export type KnownPermission = PluginKnownPermission;

export const KNOWN_PERMISSIONS = [
	{
		key: "roles:read",
		labelKey: "globalRoles.permissions.globalRolesRead.label",
		descriptionKey: "globalRoles.permissions.globalRolesRead.description",
		domain: "roles",
	},
	{
		key: "roles:write",
		labelKey: "globalRoles.permissions.globalRolesWrite.label",
		descriptionKey: "globalRoles.permissions.globalRolesWrite.description",
		domain: "roles",
	},
	{
		key: "roles:assign",
		labelKey: "globalRoles.permissions.globalRolesAssign.label",
		descriptionKey: "globalRoles.permissions.globalRolesAssign.description",
		domain: "roles",
	},
	{
		key: "users:read",
		labelKey: "globalRoles.permissions.usersRead.label",
		descriptionKey: "globalRoles.permissions.usersRead.description",
		domain: "users",
	},
	{
		key: "users:write",
		labelKey: "globalRoles.permissions.usersWrite.label",
		descriptionKey: "globalRoles.permissions.usersWrite.description",
		domain: "users",
	},
	{
		key: "users:delete",
		labelKey: "globalRoles.permissions.usersDelete.label",
		descriptionKey: "globalRoles.permissions.usersDelete.description",
		domain: "users",
	},
	{
		key: "service_accounts:read",
		labelKey: "globalRoles.permissions.serviceAccountsRead.label",
		descriptionKey: "globalRoles.permissions.serviceAccountsRead.description",
		domain: "service_accounts",
	},
	{
		key: "service_accounts:write",
		labelKey: "globalRoles.permissions.serviceAccountsWrite.label",
		descriptionKey: "globalRoles.permissions.serviceAccountsWrite.description",
		domain: "service_accounts",
	},
	{
		key: "projects:read",
		labelKey: "globalRoles.permissions.projectsRead.label",
		descriptionKey: "globalRoles.permissions.projectsRead.description",
		domain: "projects",
	},
	{
		key: "projects:create",
		labelKey: "globalRoles.permissions.projectsCreate.label",
		descriptionKey: "globalRoles.permissions.projectsCreate.description",
		domain: "projects",
	},
	{
		key: "projects:import",
		labelKey: "globalRoles.permissions.projectsImport.label",
		descriptionKey: "globalRoles.permissions.projectsImport.description",
		domain: "projects",
	},
	{
		key: "projects:write",
		labelKey: "globalRoles.permissions.projectsWrite.label",
		descriptionKey: "globalRoles.permissions.projectsWrite.description",
		domain: "projects",
	},
	{
		key: "projects:delete",
		labelKey: "globalRoles.permissions.projectsDelete.label",
		descriptionKey: "globalRoles.permissions.projectsDelete.description",
		domain: "projects",
	},
	{
		key: "project_groups:read",
		labelKey: "globalRoles.permissions.projectGroupsRead.label",
		descriptionKey: "globalRoles.permissions.projectGroupsRead.description",
		domain: "project_groups",
	},
	{
		key: "project_groups:write",
		labelKey: "globalRoles.permissions.projectGroupsWrite.label",
		descriptionKey: "globalRoles.permissions.projectGroupsWrite.description",
		domain: "project_groups",
	},
	{
		key: MANAGE_GROUP_MEMBERS,
		labelKey: "globalRoles.permissions.projectGroupsManageMembers.label",
		descriptionKey:
			"globalRoles.permissions.projectGroupsManageMembers.description",
		domain: "project_groups",
	},
	{
		key: CREATE_PROJECTS_IN_GROUPS,
		labelKey: "globalRoles.permissions.projectGroupsCreateProjects.label",
		descriptionKey:
			"globalRoles.permissions.projectGroupsCreateProjects.description",
		domain: "project_groups",
	},
	{
		key: "agents:read",
		labelKey: "globalRoles.permissions.agentsRead.label",
		descriptionKey: "globalRoles.permissions.agentsRead.description",
		domain: "agents",
	},
	{
		key: "agents:write",
		labelKey: "globalRoles.permissions.agentsWrite.label",
		descriptionKey: "globalRoles.permissions.agentsWrite.description",
		domain: "agents",
	},
	// On a workspace role these cover chat with global agents outside any
	// project; a project's conversations are granted by its own roles.
	{
		key: "conversations:read",
		labelKey: "globalRoles.permissions.conversationsRead.label",
		descriptionKey: "globalRoles.permissions.conversationsRead.description",
		domain: "agents",
	},
	{
		key: "conversations:write",
		labelKey: "globalRoles.permissions.conversationsWrite.label",
		descriptionKey: "globalRoles.permissions.conversationsWrite.description",
		domain: "agents",
	},
	{
		key: "git.identities:manage",
		labelKey: "globalRoles.permissions.gitIdentitiesManage.label",
		descriptionKey: "globalRoles.permissions.gitIdentitiesManage.description",
		domain: "git",
	},
	{
		key: "initiatives:read",
		labelKey: "globalRoles.permissions.initiativesRead.label",
		descriptionKey: "globalRoles.permissions.initiativesRead.description",
		domain: "initiatives",
	},
	{
		key: "initiatives:write",
		labelKey: "globalRoles.permissions.initiativesWrite.label",
		descriptionKey: "globalRoles.permissions.initiativesWrite.description",
		domain: "initiatives",
	},
	{
		key: "plugins:read",
		labelKey: "globalRoles.permissions.pluginsRead.label",
		descriptionKey: "globalRoles.permissions.pluginsRead.description",
		domain: "plugins",
	},
	{
		key: "plugins:write",
		labelKey: "globalRoles.permissions.pluginsWrite.label",
		descriptionKey: "globalRoles.permissions.pluginsWrite.description",
		domain: "plugins",
	},
	{
		key: "settings:write",
		labelKey: "globalRoles.permissions.settingsWrite.label",
		descriptionKey: "globalRoles.permissions.settingsWrite.description",
		domain: "settings",
	},
	{
		key: "settings.sso:write",
		labelKey: "globalRoles.permissions.settingsSsoWrite.label",
		descriptionKey: "globalRoles.permissions.settingsSsoWrite.description",
		domain: "settings",
	},
	{
		key: "settings.security:write",
		labelKey: "globalRoles.permissions.settingsSecurityWrite.label",
		descriptionKey: "globalRoles.permissions.settingsSecurityWrite.description",
		domain: "settings",
	},
] as const satisfies KnownPermission[];

export interface PermissionGroup {
	domain: string;
	labelKey: string;
	Icon: LucideIcon;
}

export const PERMISSION_GROUPS = [
	{
		domain: "roles",
		labelKey: "globalRoles.permissionGroups.globalRoles",
		Icon: Shield,
	},
	{
		domain: "users",
		labelKey: "globalRoles.permissionGroups.users",
		Icon: Users,
	},
	{
		domain: "service_accounts",
		labelKey: "globalRoles.permissionGroups.serviceAccounts",
		Icon: KeyRound,
	},
	{
		domain: "agents",
		labelKey: "globalRoles.permissionGroups.agents",
		Icon: Bot,
	},
	{
		domain: "projects",
		labelKey: "globalRoles.permissionGroups.projects",
		Icon: FolderKanban,
	},
	{
		domain: "project_groups",
		labelKey: "globalRoles.permissionGroups.projectGroups",
		Icon: Folders,
	},
	{
		domain: "initiatives",
		labelKey: "globalRoles.permissionGroups.initiatives",
		Icon: Target,
	},
	{
		domain: "git",
		labelKey: "globalRoles.permissionGroups.git",
		Icon: GitBranch,
	},
	{
		domain: "plugins",
		labelKey: "globalRoles.permissionGroups.plugins",
		Icon: Puzzle,
	},
	{
		domain: "settings",
		labelKey: "globalRoles.permissionGroups.settings",
		Icon: Settings,
	},
] as const satisfies PermissionGroup[];
