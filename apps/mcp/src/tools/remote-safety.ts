/**
 * Core tools that act on the machine the MCP server runs on: they read a
 * local file path, write a local docs mirror, or work in a local git
 * workspace. Over stdio that machine is the user's own, which is what these
 * tools are for. Behind a remote (HTTP) endpoint it is the server host, so a
 * remote caller must neither see nor call them.
 *
 * remote-mode.test.ts requires every core tool to be either listed here or
 * reviewed as remote-safe, so a new tool can't become remote by accident.
 */
export const LOCAL_ONLY_TOOL_NAMES: ReadonlySet<string> = new Set([
	// Read or write a local docs mirror (doc-mirror-tools.ts).
	"pull_docs",
	"push_docs",
	// Upload a file read from a local filePath.
	"upload_doc_file",
	"upload_task_attachment",
	// Clone into, commit in or push from a local git workspace.
	"clone_repository",
	"push_branch",
	"workspace_inspect",
	"workspace_prepare",
	"git_commit",
	"git_push",
]);
