import { DOC_FILE_TOOL_NAMES, handleDocFileTool } from "./doc-file-tools.js";
import {
	DOC_MIRROR_TOOL_NAMES,
	handleDocMirrorTool,
} from "./doc-mirror-tools.js";
import { handleFilesystemDocTool } from "./filesystem-doc-tools.js";
import { handleInitiativeTool } from "./initiative-tools.js";
import { handleProjectMemberTool } from "./member-tools.js";
import { handleProjectActivityTool } from "./project-activity-tools.js";
import { handleProjectTool } from "./project-tools.js";
import { handleSearchTool } from "./search-tools.js";
import { handleSprintTool } from "./sprint-tools.js";
import { handleTaskTool } from "./task-tools.js";
import { handleTaskTypeTool } from "./task-type-tools.js";
import type { ToolClients } from "./tool-clients.js";
import { handleViewTool } from "./view-tools.js";

/**
 * Routes the first half of the core tools (projects through views). Returns
 * a handler promise, or undefined when no tool matches so the next router can
 * try. Kept synchronous so a handler's synchronous throw reaches the caller's
 * try block.
 */
export function dispatchPrimary(
	name: string,
	args: unknown,
	clients: ToolClients,
): Promise<any> | undefined {
	if (
		name === "list_projects" ||
		name === "get_project" ||
		name === "create_project" ||
		name === "update_project" ||
		name === "delete_project" ||
		name === "list_project_groups" ||
		name === "move_project_to_group"
	) {
		return handleProjectTool(name, args, clients.apiClient);
	}

	if (name === "list_project_activities") {
		return handleProjectActivityTool(name, args, clients.apiClient);
	}

	if (
		name === "list_initiatives" ||
		name === "get_initiative" ||
		name === "list_initiative_tasks"
	) {
		return handleInitiativeTool(name, args, clients.apiClient);
	}

	if (
		name === "list_tasks" ||
		name === "get_task" ||
		name === "get_task_by_number" ||
		name === "create_task" ||
		name === "update_task" ||
		name === "delete_task"
	) {
		return handleTaskTool(
			name,
			args,
			clients.apiClient,
			clients.taskExtendedClient,
			clients.viewsClient,
		);
	}

	if (
		name === "list_sprints" ||
		name === "get_sprint" ||
		name === "create_sprint" ||
		name === "update_sprint" ||
		name === "delete_sprint" ||
		name === "complete_sprint"
	) {
		return handleSprintTool(name, args, clients.apiClient);
	}

	if (
		name === "list_docs" ||
		name === "read_doc" ||
		name === "write_doc" ||
		name === "delete_doc" ||
		name === "move_doc" ||
		name === "grep_docs" ||
		name === "edit_doc"
	) {
		return handleFilesystemDocTool(
			name,
			args,
			clients.apiClient,
			clients.docClient,
			clients.extendedClient,
		);
	}

	if (DOC_MIRROR_TOOL_NAMES.has(name)) {
		return handleDocMirrorTool(name, args, clients.docClient);
	}

	if (DOC_FILE_TOOL_NAMES.has(name)) {
		return handleDocFileTool(name, args, clients.docClient);
	}

	if (name === "search_docs" || name === "search_tasks") {
		return handleSearchTool(name, args, clients.apiClient, clients.docClient);
	}

	if (
		name === "list_project_members" ||
		name === "add_project_member" ||
		name === "get_my_project_permissions" ||
		name === "update_project_member_role" ||
		name === "remove_project_member" ||
		name === "list_project_roles" ||
		name === "create_project_role" ||
		name === "update_project_role" ||
		name === "delete_project_role"
	) {
		return handleProjectMemberTool(name, args, clients.extendedClient);
	}

	if (
		name === "list_task_types" ||
		name === "create_task_type" ||
		name === "update_task_type" ||
		name === "delete_task_type" ||
		name === "set_default_task_type" ||
		name === "list_task_statuses" ||
		name === "create_task_status" ||
		name === "update_task_status" ||
		name === "delete_task_status" ||
		name === "set_default_task_status"
	) {
		return handleTaskTypeTool(name, args, clients.extendedClient);
	}

	if (
		name === "list_views" ||
		name === "create_view" ||
		name === "reorder_views" ||
		name === "get_view" ||
		name === "update_view" ||
		name === "delete_view" ||
		name === "list_task_positions" ||
		name === "bulk_move_tasks" ||
		name === "move_task" ||
		name === "list_custom_fields" ||
		name === "create_custom_field" ||
		name === "get_custom_field" ||
		name === "update_custom_field" ||
		name === "delete_custom_field"
	) {
		return handleViewTool(name, args, clients.viewsClient);
	}

	return undefined;
}
