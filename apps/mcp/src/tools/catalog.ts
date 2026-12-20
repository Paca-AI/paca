import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { getAgentTools } from "./agent-tools.js";
import { getAnnotationTools } from "./annotation-tools.js";
import { getAskTools } from "./ask-tools.js";
import { getAttachmentTools } from "./attachment-tools.js";
import { getAutomationTools } from "./automation-tools.js";
import { getConfigBundleTools } from "./config-bundle-tools.js";
import { getConversationTools } from "./conversation-tools.js";
import { getDocActivityTools } from "./doc-activity-tools.js";
import { getDocFileTools } from "./doc-file-tools.js";
import { getDocMirrorTools } from "./doc-mirror-tools.js";
import { getDriveFileTools } from "./drive-file-tools.js";
import { getFilesystemDocTools } from "./filesystem-doc-tools.js";
import { getGitTools } from "./git-tools.js";
import { getInitiativeTools } from "./initiative-tools.js";
import { getProjectMemberTools, getProjectRoleTools } from "./member-tools.js";
import { getProjectActivityTools } from "./project-activity-tools.js";
import { getProjectTools } from "./project-tools.js";
import { getRepoTools } from "./repo-tools.js";
import { getSearchTools } from "./search-tools.js";
import { getSprintTools } from "./sprint-tools.js";
import { getTaskActivityTools } from "./task-activity-tools.js";
import { getTaskLinkTools } from "./task-link-tools.js";
import { getTaskTools } from "./task-tools.js";
import { getTaskStatusTools, getTaskTypeTools } from "./task-type-tools.js";
import { getCustomFieldTools, getViewTools } from "./view-tools.js";
import { getWorkspaceTools } from "./workspace-tools.js";

/** Returns every core MCP tool the server can expose. */
export function getAllTools(): Tool[] {
	return [
		...getProjectTools(),
		...getProjectActivityTools(),
		...getInitiativeTools(),
		...getTaskTools(),
		...getSprintTools(),
		...getFilesystemDocTools(),
		...getSearchTools(),
		...getProjectMemberTools(),
		...getProjectRoleTools(),
		...getTaskTypeTools(),
		...getTaskStatusTools(),
		...getViewTools(),
		...getCustomFieldTools(),
		...getDriveFileTools(),
		...getAttachmentTools(),
		...getTaskActivityTools(),
		...getTaskLinkTools(),
		...getAutomationTools(),
		...getAgentTools(),
		...getConfigBundleTools(),
		...getDocActivityTools(),
		...getDocMirrorTools(),
		...getDocFileTools(),
		...getRepoTools(),
		...getWorkspaceTools(),
		...getGitTools(),
		...getConversationTools(),
		...getAnnotationTools(),
		...getAskTools(),
	];
}
