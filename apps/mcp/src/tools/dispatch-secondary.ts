import { AGENT_TOOL_NAMES, handleAgentTool } from "./agent-tools.js";
import { handleAnnotationTool } from "./annotation-tools.js";
import { ASK_TOOL_NAMES, handleAskTool } from "./ask-tools.js";
import { handleAttachmentTool } from "./attachment-tools.js";
import { handleAutomationTool } from "./automation-tools.js";
import {
	CONFIG_BUNDLE_TOOL_NAMES,
	handleConfigBundleTool,
} from "./config-bundle-tools.js";
import { handleConversationTool } from "./conversation-tools.js";
import { handleDocActivityTool } from "./doc-activity-tools.js";
import {
	DRIVE_FILE_TOOL_NAMES,
	handleDriveFileTool,
} from "./drive-file-tools.js";
import { GIT_TOOL_NAMES, handleGitTool } from "./git-tools.js";
import { handleRepoTool } from "./repo-tools.js";
import { handleTaskActivityTool } from "./task-activity-tools.js";
import { handleTaskLinkTool } from "./task-link-tools.js";
import type { ToolClients } from "./tool-clients.js";
import {
	handleWorkspaceTool,
	WORKSPACE_TOOL_NAMES,
} from "./workspace-tools.js";

/**
 * Routes the second half of the core tools (files through config bundles).
 * Same contract as dispatchPrimary: synchronous, returns undefined when no
 * tool matches.
 */
export function dispatchSecondary(
	name: string,
	args: unknown,
	clients: ToolClients,
): Promise<any> | undefined {
	const gitToolNames: readonly string[] = GIT_TOOL_NAMES;
	const workspaceToolNames: readonly string[] = WORKSPACE_TOOL_NAMES;
	const askToolNames: readonly string[] = ASK_TOOL_NAMES;

	if (DRIVE_FILE_TOOL_NAMES.has(name)) {
		return handleDriveFileTool(name, args, clients.viewsClient);
	}

	if (
		name === "upload_task_attachment" ||
		name === "list_task_attachments" ||
		name === "get_attachment_download_url" ||
		name === "read_task_attachment" ||
		name === "delete_task_attachment"
	) {
		return handleAttachmentTool(name, args, clients.viewsClient);
	}

	if (
		name === "list_task_activities" ||
		name === "add_task_comment" ||
		name === "update_task_comment" ||
		name === "delete_task_comment"
	) {
		return handleTaskActivityTool(name, args, clients.taskExtendedClient);
	}

	if (
		name === "list_task_links" ||
		name === "create_task_link" ||
		name === "delete_task_link"
	) {
		return handleTaskLinkTool(name, args, clients.taskExtendedClient);
	}

	if (
		name === "get_automation" ||
		name === "create_automation" ||
		name === "update_automation" ||
		name === "delete_automation"
	) {
		return handleAutomationTool(name, args, clients.automationClient);
	}

	if (AGENT_TOOL_NAMES[name]) {
		return handleAgentTool(name, args, clients.agentClient);
	}

	if (CONFIG_BUNDLE_TOOL_NAMES[name]) {
		return handleConfigBundleTool(name, args, clients.configBundleClient);
	}

	if (
		name === "list_doc_activities" ||
		name === "add_doc_comment" ||
		name === "update_doc_comment" ||
		name === "delete_doc_comment"
	) {
		return handleDocActivityTool(name, args, clients.docClient);
	}

	if (
		name === "list_repositories" ||
		name === "clone_repository" ||
		name === "push_branch"
	) {
		return handleRepoTool(name, args, clients.apiClient);
	}

	if (gitToolNames.includes(name)) {
		return handleGitTool(name, args, clients.apiClient);
	}

	if (workspaceToolNames.includes(name)) {
		return handleWorkspaceTool(name, args, clients.apiClient);
	}

	if (name === "read_conversation") {
		return handleConversationTool(name, args, clients.conversationClient);
	}

	if (name === "list_annotations" || name === "get_annotation") {
		return handleAnnotationTool(name, args, clients.annotationClient);
	}

	if (askToolNames.includes(name)) {
		return handleAskTool(
			name,
			args,
			clients.taskExtendedClient,
			clients.docClient,
		);
	}

	return undefined;
}
