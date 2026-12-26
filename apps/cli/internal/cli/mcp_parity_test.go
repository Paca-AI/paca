package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolList is written by the MCP package's tests, so a tool added there fails
// here until it has a command or a reason to have none.
const toolList = "../../../mcp/src/__tests__/tool-names.txt"

// toolCommands is the command that does what each MCP tool does.
var toolCommands = map[string]string{
	"add_doc_comment": "doc comment add", "add_project_member": "member add", "add_task_comment": "task comment add",
	"apply_config_bundle": "bundle apply", "assignees_set": "repo assign", "bulk_move_tasks": "view bulk-move",
	"change_request_get_context": "pr view", "change_request_get_diff": "pr diff", "change_request_merge": "pr merge",
	"change_request_open": "pr open", "change_request_update": "pr edit", "checks_get": "pr checks",
	"checks_get_logs": "pr check-logs", "checks_rerun": "pr rerun", "clone_repository": "repo clone",
	"comment_list": "repo comments", "comment_post": "repo comment", "complete_file_upload": "file upload",
	"complete_sprint": "sprint complete", "create_automation": "automation create", "create_custom_field": "field create",
	"create_file_folder": "file mkdir", "create_project": "project create", "create_project_role": "role create",
	"create_sprint": "sprint create", "create_task": "task create", "create_task_link": "task link add",
	"create_task_status": "status create", "create_task_type": "type create", "create_view": "view create",
	"delete_automation": "automation delete", "delete_custom_field": "field delete", "delete_doc": "doc delete",
	"delete_doc_comment": "doc comment delete", "delete_doc_file": "doc image delete", "delete_project": "project delete",
	"delete_project_role": "role delete", "delete_sprint": "sprint delete", "delete_task": "task delete",
	"delete_task_attachment": "task attachment delete", "delete_task_comment": "task comment delete",
	"delete_task_link": "task link remove", "delete_task_status": "status delete", "delete_task_type": "type delete",
	"delete_view": "view delete", "edit_doc": "doc edit", "export_config_bundle": "bundle export",
	"get_annotation": "annotation view", "get_attachment_download_url": "task attachment url",
	"get_automation": "automation view", "get_custom_field": "field view", "get_file_download_url": "file url",
	"get_initiative": "initiative view", "get_my_project_permissions": "member permissions", "get_project": "project view",
	"get_sprint": "sprint view", "get_task": "task view", "get_task_by_number": "task number", "get_view": "view view",
	"grep_docs": "doc grep", "issue_get": "issue view", "issue_list": "issue list", "labels_add": "repo label",
	"list_agents": "agent list", "list_annotations": "annotation list", "list_custom_fields": "field list",
	"list_doc_activities": "doc activity", "list_docs": "doc list", "list_files": "file list",
	"list_initiative_tasks": "initiative tasks", "list_initiatives": "initiative list",
	"list_project_activities": "project activity", "list_project_members": "member list",
	"list_project_groups": "project group list", "move_project_to_group": "project move",
	"list_project_roles": "role list", "list_projects": "project list", "list_repositories": "repo list",
	"list_sprints": "sprint list", "list_task_activities": "task activity", "list_task_attachments": "task attachment list",
	"list_task_links": "task link list", "list_task_positions": "view positions", "list_task_statuses": "status list",
	"list_task_types": "type list", "list_tasks": "task list", "list_trashed_files": "file trashed", "list_views": "view list",
	"move_doc": "doc set", "move_task": "view move", "preview_config_bundle": "bundle preview", "pull_docs": "doc pull",
	"push_docs": "doc push", "read_conversation": "conversation view", "read_doc": "doc read",
	"read_doc_file": "doc image url", "read_task_attachment": "task attachment read",
	"remove_project_member": "member remove", "reorder_views": "view reorder", "repo_get_file": "repo file",
	"repo_search_code": "repo search", "restore_file": "file restore", "review_list": "pr reviews",
	"review_list_threads": "pr threads", "review_reply_thread": "pr reply",
	"review_resolve_thread": "pr resolve", "review_submit": "pr review", "reviewers_request": "pr request-review",
	"search_docs": "doc search", "search_tasks": "search", "set_default_task_status": "status set-default",
	"set_default_task_type": "type set-default", "start_file_upload": "file upload", "trash_file": "file trash",
	"update_automation": "automation edit", "update_custom_field": "field edit", "update_doc_comment": "doc comment edit",
	"update_file": "file edit", "update_project": "project edit", "update_project_member_role": "member set-roles",
	"update_project_role": "role edit", "update_sprint": "sprint edit", "update_task": "task edit",
	"update_task_comment": "task comment edit", "update_task_status": "status edit", "update_task_type": "type edit",
	"update_view": "view edit", "upload_doc_file": "doc image upload", "upload_task_attachment": "task attach",
	"write_doc": "doc write",
}

// toolsWithoutCommand are the tools that only make sense inside an agent's
// session. All of them stay reachable with "paca mcp call".
var toolsWithoutCommand = map[string]string{
	"ask_user_question": "asks the person in an agent conversation",
	"git_commit":        "commits in the agent's workspace: use git",
	"git_push":          "pushes the agent's workspace: use git push (see repo clone)",
	"push_branch":       "pushes the agent's workspace: use git push (see repo clone)",
	"workspace_inspect": "the agent's sandbox workspace",
	"workspace_prepare": "the agent's sandbox workspace",
}

func TestEveryMCPToolHasACommand(t *testing.T) {
	raw, err := os.ReadFile(toolList)
	require.NoError(t, err)
	root := (&App{Getenv: func(string) string { return "" }}).root()

	tools := map[string]bool{}
	for _, tool := range strings.Fields(string(raw)) {
		tools[tool] = true
		command, ok := toolCommands[tool]
		if !ok {
			assert.NotEmpty(t, toolsWithoutCommand[tool], "tool %q has no command", tool)
			continue
		}
		found, rest, err := root.Find(strings.Fields(command))
		require.NoError(t, err, "tool %q", tool)
		assert.Empty(t, rest, "tool %q: there is no command %q", tool, command)
		assert.Equal(t, "paca "+command, found.CommandPath(), "tool %q", tool)
	}
	for tool := range toolCommands {
		assert.True(t, tools[tool], "%q is not an MCP tool", tool)
	}
	for tool := range toolsWithoutCommand {
		assert.True(t, tools[tool], "%q is not an MCP tool", tool)
	}
}
