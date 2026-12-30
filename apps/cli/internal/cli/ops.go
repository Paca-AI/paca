package cli

import "net/url"

// op is a command that is one API request.
type op struct {
	// cmd is the command path: "task list".
	cmd string
	// route is "METHOD /path". {project} comes from --project (or is an
	// optional argument of the project commands); every other {name} is a
	// required argument, in order. Those naming something (see resolve) also
	// accept a name or number.
	route string
	short string
	// flags is a comma-separated list of "name[=key][:type][!]", sent in the
	// body, or in the query with a "?" prefix. See flagKinds.
	flags string
	// cols are the columns of a list.
	cols string
	// text and base64 name the field of an answer that is what was asked for,
	// such as a diff or a file. People get that alone; --json gets everything.
	text, base64 string
	// current is set on a route that replaces the whole object, where what is
	// not sent is reset.
	current *current
	// fill completes the query with what the server needs and no flag gave.
	fill func(url.Values)
}

// current says where to read the object a route replaces, so that what the
// command does not set is sent back as it is.
type current struct {
	from string   // the path of the read, with the route's {names}
	pick string   // when that reads a list: "field={name}", the item meant
	keep []string // the body fields to send back
}

var (
	roleFields = []string{"name", "description", "policy"}
	ssoFields  = []string{"slug", "display_name", "issuer_url", "client_id", "scopes", "enabled", "auto_provision",
		"link_by_email", "allowed_domains", "group_policy_enabled", "group_claim", "allowed_groups"}
)

// viewContext names the views meant: the server assumes a sprint's, which
// needs the sprint, so without one this is the backlog.
func viewContext(q url.Values) {
	if q.Get("sprint_id") == "null" {
		q.Del("sprint_id")
	}
	switch {
	case q.Get("context") != "":
	case q.Get("sprint_id") != "":
		q.Set("context", "sprint")
	default:
		q.Set("context", "backlog")
	}
}

const (
	// How a list pages: by cursor, by page number or by offset.
	cursorFlags = "?limit=page_size:i,?cursor"
	pageFlags   = "?limit=page_size:i,?page:i"
	offsetFlags = "?limit=page_size:i,?offset:i"
	taskBody    = "title,description:md,status=status_id:status,type=task_type_id:tasktype,sprint=sprint_id:sprint," +
		"parent=parent_task_id:task,assignee=assignee_ids:members,reporter=reporter_id:member," +
		"importance:i,story-points:i,start-date:date,due-date:date,tags:ss,custom-fields:j"
	taskFilters = "?sprint=sprint_id:sprint,?sprints=sprint_ids:sprints,?status=status_ids:statuses,?assignee=assignee_id:member," +
		"?assignees=assignee_ids:members,?reporters=reporter_ids:members,?parent=parent_task_id:task,?epic=epic_id:task," +
		"?type=task_type_ids:tasktypes,?search,?tags:ss,?importance=importance_ranges:j,?due-before=due_date_before," +
		"?due-after=due_date_after,?start-before=start_date_before,?start-after=start_date_after," +
		"?exclude-subtasks:b"
	viewScope = "?context,?sprint=sprint_id:sprint"

	taskCols = "task_number:NUMBER,title:TITLE,status:STATUS,importance:PRIORITY,story_points:POINTS,id:ID"

	// What an agent is made of. The four agent routes take different parts.
	agentFields = "description,llm-provider,llm-model,llm-api-key,llm-base-url," +
		"acp-provider,acp-command:ss,acp-model,acp-effort,system-prompt:text,max-iterations:i,timeout-minutes:i," +
		"git-committer-name,git-committer-email,docker=docker_enabled:b,parallelism=parallelism_limit:i," +
		"assigned-comment-trigger:b,assigned-comment-window-minutes:i,trigger-task-assigned:b," +
		"trigger-comment-mention:b,trigger-description-write:b,trigger-automation-message:b,trigger-chat-message:b"
	agentType  = "type=agent_type"
	agentCLI   = "cli-provider,cli-model,cli-auth-mode,cli-api-key"
	agentPlace = "environment=default_environment_id:environment,folder=default_folder_id"
	agentReach = "allowed-project=allowed_project_ids:projects"
	agentCols  = "handle:HANDLE,name:NAME,agent_type:TYPE,id:ID"

	chatBody   = "message:text!,context=context_items:j,on-busy"
	startBody  = chatBody + ",environment=environment_id:environment,folder=folder_id"
	convCols   = "id:ID,title:TITLE,status:STATUS,created_at:CREATED"
	convFilter = "?status,?agent=agent_id:agent,?search,?trigger=trigger_type," + cursorFlags
	eventFlags = "?after,?before,?limit:i"

	eventCols = "event_type:TYPE,event_source:FROM,payload:WHAT"
	roleBody  = "name!,description,policy:j"
	sprintOk  = "goal,start-date:date,end-date:date,status"
	fileCols  = "name:NAME,kind:KIND,size:SIZE,updated_at:UPDATED,id:ID"

	chatCols       = "created_at:CREATED,last_message_at:LAST,id:ID"
	activityCols   = "created_at:WHEN,activity_type:TYPE,actor_name:WHO,id:ID"
	providerCols   = "display_name:NAME,id:ID"
	connectionCols = "handle:HANDLE,display_name:NAME,host:HOST,id:ID"

	initiativeBody = "description:md,status,importance:i,owner=owner_id,start-date:date,target-date:date,metric:j"
	ssoBody        = "slug,display-name,issuer-url,client-id,client-secret,scopes:ss,enabled:b,auto-provision:b," +
		"link-by-email:b,allowed-domains:ss,group-policy-enabled:b,group-claim,allowed-groups:ss"
)

var ops = []op{
	// Projects.
	{cmd: "project list", route: "GET /projects", short: "List projects", flags: pageFlags, cols: "task_id_prefix:PREFIX,name:NAME,id:ID"},
	{cmd: "project view", route: "GET /projects/{project}", short: "Show a project"},
	{cmd: "project create", route: "POST /projects", short: "Create a project", flags: "name!,description,prefix=task_id_prefix,settings:j,group=project_group_id:group"},
	{cmd: "project edit", route: "PATCH /projects/{project}", short: "Change a project", flags: "name,description,prefix=task_id_prefix,settings:j"},
	{cmd: "project delete", route: "DELETE /projects/{project}", short: "Delete a project"},
	{cmd: "project stats", route: "GET /projects/workspace-stats", short: "Task counts across projects"},
	{cmd: "project trend", route: "GET /projects/workspace-trend", short: "Created and completed tasks over time", flags: "?days:i"},
	{cmd: "project activity", route: "GET /projects/{project}/activities", short: "What happened in a project", flags: "?actor=actor_id,?type=activity_type,?search,?after=created_after,?before=created_before," + cursorFlags, cols: activityCols},
	{cmd: "project jev set", route: "PATCH /projects/{project}/jev-config", short: "Configure the project's Jev model", flags: "api-key,base-url,model"},
	{cmd: "project jev test", route: "POST /projects/{project}/jev-config/test", short: "Test the project's Jev model"},
	{cmd: "project avatar remove", route: "DELETE /projects/{project}/avatar", short: "Remove a project's picture"},
	{cmd: "project move", route: "PUT /projects/{project}/group", short: "Move a project to a group (\"none\" takes it out)", flags: "group=project_group_id:group!"},
	{cmd: "project star", route: "PUT /projects/{project}/star", short: "Star or unstar a project", flags: "starred:b!"},
	{cmd: "project shortlist", route: "GET /users/me/project-shortlist", short: "The projects you starred or opened lately"},
	{cmd: "project group list", route: "GET /project-groups", short: "List project groups", cols: "name:NAME,project_count:PROJECTS,id:ID"},
	{cmd: "project group create", route: "POST /project-groups", short: "Create a project group", flags: "name!"},
	{cmd: "project group rename", route: "PATCH /project-groups/{group}", short: "Rename a project group", flags: "name!"},
	{cmd: "project group delete", route: "DELETE /project-groups/{group}", short: "Delete a project group; its projects stay"},
	{cmd: "project group member list", route: "GET /project-groups/{group}/members", short: "Who is in a project group", flags: "?search," + cursorFlags, cols: "username:USERNAME,name:NAME,type:TYPE,account_id:ID"},
	{cmd: "project group member set", route: "PUT /project-groups/{group}/members/{who}", short: "Give somebody roles in every project of a group (\"--role none\" takes them out)", flags: "role=role_ids:roles!"},
	{cmd: "search", route: "GET /search", short: "Search projects, tasks and documents", flags: "?q!,?limit:i"},

	// Tasks.
	{cmd: "task list", route: "GET /projects/{project}/tasks", short: "List tasks", flags: taskFilters + ",?sort=sort_by," + cursorFlags, cols: taskCols},
	{cmd: "task count", route: "GET /projects/{project}/tasks/count", short: "Count tasks", flags: taskFilters},
	{cmd: "task columns", route: "GET /projects/{project}/tasks/columns", short: "List the columns a board has by assignee, reporter, tags or a custom field", flags: taskFilters + ",?column-by=column_by!"},
	{cmd: "task board", route: "GET /projects/{project}/tasks/view", short: "Tasks as a view groups them", flags: taskFilters + ",?sort=sort_by,?view=view_id,?column-by=column_by,?column-keys=column_keys:j,?swimlane-by=swimlane_by,?limit:i"},
	{cmd: "task tags", route: "GET /projects/{project}/tasks/tags", short: "List the tags in use"},
	{cmd: "task view", route: "GET /projects/{project}/tasks/{task}", short: "Show a task (id, number or KEY-12)"},
	{cmd: "task number", route: "GET /projects/{project}/tasks/by-number/{number}", short: "Show a task by its number"},
	{cmd: "task key", route: "GET /tasks/by-key/{key}", short: "Show a task by its key, in any project"},
	{cmd: "task create", route: "POST /projects/{project}/tasks", short: "Create a task", flags: taskBody + ",assignment-mode"},
	{cmd: "task edit", route: "PATCH /projects/{project}/tasks/{task}", short: "Change a task (\"none\" clears a field)", flags: taskBody + ",assignment-mode"},
	{cmd: "task delete", route: "DELETE /projects/{project}/tasks/{task}", short: "Delete a task"},
	{cmd: "task bulk-edit", route: "POST /projects/{project}/tasks/bulk-update", short: "Change several tasks", flags: "task=task_ids:tasks!,status=status_id:status,type=task_type_id:tasktype,sprint=sprint_id:sprint,parent=parent_task_id:task,assignee=assignee_ids:members,add-assignee=add_assignee_ids:members,importance:i,story-points:i,start-date:date,due-date:date,custom-fields:j"},
	{cmd: "task bulk-delete", route: "POST /projects/{project}/tasks/bulk-delete", short: "Delete several tasks", flags: "task=task_ids:tasks!"},
	{cmd: "task write-with-ai", route: "POST /projects/{project}/tasks/{task}/write-with-ai", short: "Ask an agent to write the description", flags: "agent=agent_id:agent!"},
	{cmd: "task mine", route: "GET /users/me/tasks", short: "Tasks assigned to you, in every project", flags: cursorFlags, cols: taskCols},
	{cmd: "task waiting", route: "GET /users/me/waiting-tasks", short: "Tasks waiting on you", flags: "?limit=page_size:i", cols: taskCols},
	{cmd: "task initiatives", route: "GET /projects/{project}/tasks/{task}/initiatives", short: "Initiatives a task belongs to"},

	{cmd: "task activity", route: "GET /projects/{project}/tasks/{task}/activities", short: "Comments and history of a task", flags: cursorFlags, cols: activityCols},
	{cmd: "task comment add", route: "POST /projects/{project}/tasks/{task}/activities/comments", short: "Comment on a task", flags: "body=content:md!"},
	{cmd: "task comment edit", route: "PATCH /projects/{project}/tasks/{task}/activities/comments/{comment}", short: "Change a comment", flags: "body=content:md!"},
	{cmd: "task comment delete", route: "DELETE /projects/{project}/tasks/{task}/activities/comments/{comment}", short: "Delete a comment"},

	{cmd: "task link list", route: "GET /projects/{project}/tasks/{task}/links", short: "Links of a task", flags: cursorFlags, cols: "display_link_type:LINK,linked_task.task_number:NUMBER,linked_task.title:TITLE,id:ID"},
	{cmd: "task link add", route: "POST /projects/{project}/tasks/{task}/links", short: "Link a task to another", flags: "to=target_task_id:task!,type=link_type!"},
	{cmd: "task link remove", route: "DELETE /projects/{project}/tasks/{task}/links/{link}", short: "Remove a link"},
	{cmd: "task link all", route: "GET /projects/{project}/task-links", short: "Every link of one type between the project's tasks", flags: "?type=link_type!," + cursorFlags},

	{cmd: "task attachment list", route: "GET /projects/{project}/tasks/{task}/attachments", short: "Files attached to a task, or in one of its folders", flags: "?folder=folder_id," + cursorFlags, cols: "file.file_name:NAME,file.file_size:SIZE,file.content_type:TYPE,id:ID"},
	{cmd: "task attachment folders", route: "GET /projects/{project}/tasks/{task}/attachments/folders", short: "The folders of a task's attachments"},
	{cmd: "task attachment mkdir", route: "POST /projects/{project}/tasks/{task}/attachments/folders", short: "Create a folder for a task's attachments", flags: "name!,parent=parent_id"},
	{cmd: "task attachment view", route: "GET /projects/{project}/tasks/{task}/attachments/{attachment}", short: "Show an attachment"},
	{cmd: "task attachment url", route: "GET /projects/{project}/tasks/{task}/attachments/{attachment}/download-url", short: "A download link"},
	{cmd: "task attachment read", route: "GET /projects/{project}/tasks/{task}/attachments/{attachment}/content", short: "Print an attachment"},
	{cmd: "task attachment delete", route: "DELETE /projects/{project}/tasks/{task}/attachments/{attachment}", short: "Delete an attachment"},

	{cmd: "task git view", route: "GET /projects/{project}/tasks/{task}/git", short: "Pull requests and branches of a task"},
	{cmd: "task git link-pr", route: "POST /projects/{project}/tasks/{task}/git/change-requests", short: "Link a pull request", flags: "repository=repository_id:repo!,number!"},
	{cmd: "task git unlink-pr", route: "DELETE /projects/{project}/tasks/{task}/git/change-requests/{number}", short: "Unlink a pull request", flags: "?repository=repository_id:repo!"},
	{cmd: "task git link-branch", route: "POST /projects/{project}/tasks/{task}/git/branches", short: "Link a branch", flags: "repository=repository_id:repo!,branch!"},
	{cmd: "task git create-branch", route: "POST /projects/{project}/tasks/{task}/git/branches/new", short: "Create a branch for a task", flags: "repository=repository_id:repo!,branch!,from"},
	{cmd: "task git unlink-branch", route: "DELETE /projects/{project}/tasks/{task}/git/branches", short: "Unlink a branch", flags: "?repository=repository_id:repo!,?branch!"},

	// Statuses, types and custom fields.
	{cmd: "status list", route: "GET /projects/{project}/task-statuses", short: "List task statuses", cols: "name:NAME,category:CATEGORY,position:POSITION,id:ID"},
	{cmd: "status create", route: "POST /projects/{project}/task-statuses", short: "Create a status", flags: "name!,category!,color,position:i"},
	{cmd: "status edit", route: "PATCH /projects/{project}/task-statuses/{status}", short: "Change a status", flags: "name,category,color,position:i"},
	{cmd: "status delete", route: "DELETE /projects/{project}/task-statuses/{status}", short: "Delete a status"},
	{cmd: "status reorder", route: "PUT /projects/{project}/task-statuses/positions", short: "Set the order of statuses", flags: "status=status_ids:statuses!"},
	{cmd: "status set-default", route: "PUT /projects/{project}/task-statuses/{status}/set-default", short: "Make a status the default"},
	{cmd: "type list", route: "GET /projects/{project}/task-types", short: "List task types", cols: "name:NAME,is_default:DEFAULT,id:ID"},
	{cmd: "type create", route: "POST /projects/{project}/task-types", short: "Create a task type", flags: "name!,icon,color,description"},
	{cmd: "type edit", route: "PATCH /projects/{project}/task-types/{tasktype}", short: "Change a task type", flags: "name,icon,color,description"},
	{cmd: "type delete", route: "DELETE /projects/{project}/task-types/{tasktype}", short: "Delete a task type"},
	{cmd: "type set-default", route: "PUT /projects/{project}/task-types/{tasktype}/set-default", short: "Make a task type the default"},
	{cmd: "field list", route: "GET /projects/{project}/custom-fields", short: "List custom fields", cols: "field_key:KEY,display_name:NAME,field_type:TYPE,id:ID"},
	{cmd: "field view", route: "GET /projects/{project}/custom-fields/{field}", short: "Show a custom field"},
	{cmd: "field create", route: "POST /projects/{project}/custom-fields", short: "Create a custom field", flags: "key=field_key!,name=display_name!,type=field_type!,options:j,required=is_required:b,search=use_in_search:b,rows:i"},
	{cmd: "field edit", route: "PATCH /projects/{project}/custom-fields/{field}", short: "Change a custom field", flags: "name=display_name,type=field_type,options:j,required=is_required:b,search=use_in_search:b,rows:i"},
	{cmd: "field delete", route: "DELETE /projects/{project}/custom-fields/{field}", short: "Delete a custom field"},

	// Sprints.
	{cmd: "sprint list", route: "GET /projects/{project}/sprints", short: "List sprints", flags: "?status,?search,?sort," + cursorFlags, cols: "name:NAME,status:STATUS,start_date:START,end_date:END,id:ID"},
	{cmd: "sprint view", route: "GET /projects/{project}/sprints/{sprint}", short: "Show a sprint"},
	{cmd: "sprint create", route: "POST /projects/{project}/sprints", short: "Create a sprint", flags: "name!," + sprintOk},
	{cmd: "sprint edit", route: "PATCH /projects/{project}/sprints/{sprint}", short: "Change a sprint", flags: "name," + sprintOk},
	{cmd: "sprint delete", route: "DELETE /projects/{project}/sprints/{sprint}", short: "Delete a sprint"},
	{cmd: "sprint complete", route: "POST /projects/{project}/sprints/{sprint}/complete", short: "Complete a sprint", flags: "move-to=move_to_sprint_id:sprint"},

	// Views.
	{cmd: "view list", route: "GET /projects/{project}/views", short: "List views", flags: viewScope, fill: viewContext, cols: "name:NAME,view_type:TYPE,position:POSITION,id:ID"},
	{cmd: "view view", route: "GET /projects/{project}/views/{view}", short: "Show a view"},
	{cmd: "view create", route: "POST /projects/{project}/views", short: "Create a view", flags: "name!,type=view_type!,config:j,position:f," + viewScope, fill: viewContext},
	{cmd: "view edit", route: "PATCH /projects/{project}/views/{view}", short: "Change a view", flags: "name,type=view_type,config:j,position:f"},
	{cmd: "view delete", route: "DELETE /projects/{project}/views/{view}", short: "Delete a view"},
	{cmd: "view reorder", route: "PUT /projects/{project}/views/positions", short: "Set the order of views", flags: "view=view_ids:ss!," + viewScope, fill: viewContext},
	{cmd: "view config set", route: "PUT /projects/{project}/views/{view}/config", short: "Save your own settings of a view", flags: "config:j!"},
	{cmd: "view config reset", route: "DELETE /projects/{project}/views/{view}/config", short: "Drop your own settings of a view"},
	{cmd: "view positions", route: "GET /projects/{project}/views/{view}/task-positions", short: "Manual task order of a view"},
	{cmd: "view bulk-move", route: "PUT /projects/{project}/views/{view}/task-positions", short: "Move several tasks", flags: "items:j!"},
	{cmd: "view move", route: "PUT /projects/{project}/views/{view}/task-positions/{task}", short: "Move a task", flags: "position:f!,group-key"},

	// Project members and roles.
	{cmd: "member list", route: "GET /projects/{project}/members", short: "List project members", flags: "?search,?type=member_type,?role=role_id:role," + cursorFlags, cols: "username:USERNAME,full_name:NAME,member_type:TYPE,id:ID"},
	{cmd: "member add", route: "POST /projects/{project}/members", short: "Add a user, agent or service account", flags: "user=user_id:user,agent=agent_id:agent,service-account=service_account_id:account,role=role_ids:roles!,description"},
	{cmd: "member edit", route: "PATCH /projects/{project}/members/{member}", short: "Change a member's description", flags: "description!"},
	{cmd: "member remove", route: "DELETE /projects/{project}/members/{member}", short: "Remove a member"},
	{cmd: "member roles", route: "GET /projects/{project}/members/{member}/roles", short: "Roles of a member"},
	{cmd: "member set-roles", route: "PUT /projects/{project}/members/{member}/roles", short: "Replace the roles of a member", flags: "role=role_ids:roles!"},
	{cmd: "member request", route: "POST /projects/{project}/access-requests", short: "Ask to be let into a project, by its id", flags: "message"},
	{cmd: "member requests", route: "GET /projects/{project}/access-requests", short: "Who asks to be let in; accept with \"member add\"", cols: "username:USERNAME,full_name:NAME,message:MESSAGE,user_id:ID"},
	{cmd: "member decline", route: "DELETE /projects/{project}/access-requests/{user}", short: "Decline a request to be let in"},
	{cmd: "member permissions", route: "GET /projects/{project}/members/me/permissions", short: "Your permissions in the project"},
	{cmd: "member check", route: "POST /projects/{project}/members/me/permissions/check", short: "Check whether you may do something", flags: "checks:j!"},

	{cmd: "role list", route: "GET /projects/{project}/roles", short: "List project roles", flags: cursorFlags, cols: "name:NAME,description:DESCRIPTION,id:ID"},
	{cmd: "role view", route: "GET /projects/{project}/roles/{role}", short: "Show a role"},
	{cmd: "role create", route: "POST /projects/{project}/roles", short: "Create a role", flags: roleBody},
	{cmd: "role edit", route: "PUT /projects/{project}/roles/{role}", short: "Change a role", flags: "name,description,policy:j",
		current: &current{from: "/projects/{project}/roles/{role}", keep: roleFields}},
	{cmd: "role delete", route: "DELETE /projects/{project}/roles/{role}", short: "Delete a role"},
	{cmd: "role actions", route: "GET /projects/{project}/roles/actions", short: "Actions a project role can grant"},
	{cmd: "role attributes", route: "GET /projects/{project}/roles/attribute-schema", short: "Attributes a condition can use"},
	{cmd: "role validate", route: "POST /projects/{project}/roles/validate", short: "Check a policy", flags: "policy:j!"},
	{cmd: "role simulate", route: "POST /projects/{project}/roles/simulate", short: "What a policy would allow", flags: "policy:j,principal:j,action!,resource!,attributes:j"},

	// Automations.
	{cmd: "automation list", route: "GET /projects/{project}/automations", short: "List automations", flags: "?status,?search," + cursorFlags, cols: "name:NAME,status:STATUS,id:ID"},
	{cmd: "automation view", route: "GET /projects/{project}/automations/{automation}", short: "Show an automation with its graph"},
	{cmd: "automation create", route: "POST /projects/{project}/automations", short: "Create an automation", flags: "name!,description"},
	{cmd: "automation edit", route: "PATCH /projects/{project}/automations/{automation}", short: "Rename an automation", flags: "name,description"},
	{cmd: "automation delete", route: "DELETE /projects/{project}/automations/{automation}", short: "Delete an automation"},
	{cmd: "automation activate", route: "POST /projects/{project}/automations/{automation}/activate", short: "Turn an automation on"},
	{cmd: "automation deactivate", route: "POST /projects/{project}/automations/{automation}/deactivate", short: "Turn an automation off"},
	{cmd: "automation node add", route: "POST /projects/{project}/automations/{automation}/nodes", short: "Add a node", flags: "kind!,type!,config:j,x=pos_x:f,y=pos_y:f"},
	{cmd: "automation node edit", route: "PATCH /projects/{project}/automations/{automation}/nodes/{node}", short: "Change a node", flags: "config:j,x=pos_x:f,y=pos_y:f"},
	{cmd: "automation node remove", route: "DELETE /projects/{project}/automations/{automation}/nodes/{node}", short: "Remove a node"},
	{cmd: "automation node webhook-token", route: "POST /projects/{project}/automations/{automation}/nodes/{node}/webhook-token", short: "New webhook token of a node"},
	{cmd: "automation edge add", route: "POST /projects/{project}/automations/{automation}/edges", short: "Connect two nodes", flags: "from=source_node_id!,handle=source_handle,to=target_node_id!"},
	{cmd: "automation edge remove", route: "DELETE /projects/{project}/automations/{automation}/edges/{edge}", short: "Disconnect two nodes"},
	{cmd: "automation runs", route: "GET /projects/{project}/automations/{automation}/runs", short: "Runs of an automation", flags: cursorFlags, cols: "status:STATUS,started_at:STARTED,finished_at:FINISHED,id:ID"},
	{cmd: "automation steps", route: "GET /projects/{project}/automations/{automation}/runs/{run}/steps", short: "Steps of a run", cols: "status:STATUS,node_id:NODE,error:ERROR,executed_at:WHEN,id:ID"},
	{cmd: "automation dependencies", route: "GET /projects/{project}/automation-dependency-map", short: "Which automations trigger which"},
	{cmd: "automation node-types", route: "GET /projects/{project}/automation-plugin-node-types", short: "Node types plugins add"},

	// Documents. read, write, edit, pull, push and upload are in docs.go.
	{cmd: "doc list", route: "GET /projects/{project}/docs", short: "List documents", flags: "?folder=folder_id,?search," + cursorFlags, cols: "title:TITLE,folder:FOLDER,updated_at:UPDATED,id:ID"},
	{cmd: "doc view", route: "GET /projects/{project}/docs/{doc}", short: "Show a document's details"},
	{cmd: "doc create", route: "POST /projects/{project}/docs", short: "Create a document", flags: "title!,folder=folder_id,content:md,note,task"},
	{cmd: "doc export", route: "GET /projects/{project}/docs/{doc}/markdown", short: "The document as a Markdown file"},
	{cmd: "doc set", route: "PATCH /projects/{project}/docs/{doc}", short: "Rename, move or lock a document", flags: "title,folder=folder_id,position:i,lock=source_locked:b,note,client,task"},
	{cmd: "doc delete", route: "DELETE /projects/{project}/docs/{doc}", short: "Delete a document"},
	{cmd: "doc search", route: "GET /projects/{project}/docs/search", short: "Search documents", flags: "?q!,?limit:i"},
	{cmd: "doc changes", route: "GET /projects/{project}/docs/changes", short: "What changed since a cursor", flags: "?since"},
	{cmd: "doc batch", route: "POST /projects/{project}/docs/batch-get", short: "Read several documents", flags: "id=ids:ss!"},
	{cmd: "doc folder list", route: "GET /projects/{project}/docs/folders", short: "List the folders at the top, or inside another", flags: "?parent=parent_id,?name," + cursorFlags, cols: "name:NAME,parent:PARENT,id:ID"},
	{cmd: "doc folder path", route: "GET /projects/{project}/docs/folders/{folder}/path", short: "A folder and its parents"},
	{cmd: "doc folder create", route: "POST /projects/{project}/docs/folders", short: "Create a folder", flags: "name!,parent=parent_id"},
	{cmd: "doc folder edit", route: "PATCH /projects/{project}/docs/folders/{folder}", short: "Rename or move a folder", flags: "name,parent=parent_id,position:i"},
	{cmd: "doc folder delete", route: "DELETE /projects/{project}/docs/folders/{folder}", short: "Delete a folder"},
	{cmd: "doc history list", route: "GET /projects/{project}/docs/{doc}/snapshots", short: "Versions of a document", flags: cursorFlags, cols: "created_at:WHEN,title:TITLE,id:ID"},
	{cmd: "doc history view", route: "GET /projects/{project}/docs/{doc}/snapshots/{snapshot}", short: "Show a version"},
	{cmd: "doc activity", route: "GET /projects/{project}/docs/{doc}/activities", short: "Comments and history of a document", flags: cursorFlags, cols: activityCols},
	{cmd: "doc comment add", route: "POST /projects/{project}/docs/{doc}/comments", short: "Comment on a document", flags: "body=content:md!"},
	{cmd: "doc comment edit", route: "PATCH /projects/{project}/docs/{doc}/comments/{comment}", short: "Change a comment", flags: "body=content:md!"},
	{cmd: "doc comment delete", route: "DELETE /projects/{project}/docs/{doc}/comments/{comment}", short: "Delete a comment"},
	{cmd: "doc image url", route: "GET /projects/{project}/docs/{doc}/files/{file}/download-url", short: "A link to a document's file"},
	{cmd: "doc image delete", route: "DELETE /projects/{project}/docs/{doc}/files/{file}", short: "Delete a document's file"},

	// Project files. upload and download are in files.go.
	{cmd: "file list", route: "GET /projects/{project}/files/nodes", short: "List project files", flags: "?parent=parent_id,?search=q,?type,?sort,?order," + offsetFlags, cols: fileCols},
	{cmd: "file view", route: "GET /projects/{project}/files/nodes/{node}", short: "Show a file or folder"},
	{cmd: "file path", route: "GET /projects/{project}/files/nodes/{node}/path", short: "A file and its parents"},
	{cmd: "file url", route: "GET /projects/{project}/files/nodes/{node}/download-url", short: "A download link", flags: "?download:b"},
	{cmd: "file relations", route: "GET /projects/{project}/files/nodes/{node}/relations", short: "Where a file is used"},
	{cmd: "file mkdir", route: "POST /projects/{project}/files/folders", short: "Create a folder", flags: "name!,parent=parent_id"},
	{cmd: "file edit", route: "PATCH /projects/{project}/files/nodes/{node}", short: "Rename or move (--move with --parent)", flags: "name,move:b,parent=parent_id"},
	{cmd: "file trash", route: "DELETE /projects/{project}/files/nodes/{node}", short: "Move a file to the trash (--force for a task's folder that still has files)", flags: "?force:b"},
	{cmd: "file trashed", route: "GET /projects/{project}/files/trash", short: "Files in the trash", flags: offsetFlags, cols: fileCols},
	{cmd: "file restore", route: "POST /projects/{project}/files/nodes/{node}/restore", short: "Restore from the trash"},
	{cmd: "file purge", route: "DELETE /projects/{project}/files/nodes/{node}/permanent", short: "Delete for good"},
	{cmd: "file star", route: "PUT /projects/{project}/files/nodes/{node}/star", short: "Star or unstar", flags: "starred:b!"},
	{cmd: "file starred", route: "GET /projects/{project}/files/starred", short: "Starred files", flags: offsetFlags, cols: fileCols},
	{cmd: "file recent", route: "GET /projects/{project}/files/recent", short: "Recently opened files", cols: fileCols},
	{cmd: "file opened", route: "POST /projects/{project}/files/nodes/{node}/open", short: "Record that you opened a file"},

	// Workspace files.
	{cmd: "workspace-file list", route: "GET /files/nodes", short: "List workspace files", flags: "?parent=parent_id,?search=q,?type,?sort,?order," + offsetFlags, cols: fileCols},
	{cmd: "workspace-file roots", route: "GET /files/roots", short: "The file areas you can see"},
	{cmd: "workspace-file view", route: "GET /files/nodes/{node}", short: "Show a file or folder"},
	{cmd: "workspace-file path", route: "GET /files/nodes/{node}/path", short: "A file and its parents"},
	{cmd: "workspace-file url", route: "GET /files/nodes/{node}/download-url", short: "A download link", flags: "?download:b"},
	{cmd: "workspace-file relations", route: "GET /files/nodes/{node}/relations", short: "Where a file is used"},
	{cmd: "workspace-file mkdir", route: "POST /files/folders", short: "Create a folder", flags: "name!,parent=parent_id"},
	{cmd: "workspace-file edit", route: "PATCH /files/nodes/{node}", short: "Rename or move", flags: "name,move:b,parent=parent_id"},
	{cmd: "workspace-file trash", route: "DELETE /files/nodes/{node}", short: "Move to the trash"},
	{cmd: "workspace-file trashed", route: "GET /files/trash", short: "Files in the trash", flags: offsetFlags, cols: fileCols},
	{cmd: "workspace-file restore", route: "POST /files/nodes/{node}/restore", short: "Restore from the trash"},
	{cmd: "workspace-file purge", route: "DELETE /files/nodes/{node}/permanent", short: "Delete for good"},
	{cmd: "workspace-file star", route: "PUT /files/nodes/{node}/star", short: "Star or unstar", flags: "starred:b!"},
	{cmd: "workspace-file starred", route: "GET /files/starred", short: "Starred files", flags: offsetFlags, cols: fileCols},
	{cmd: "workspace-file recent", route: "GET /files/recent", short: "Recently opened files", cols: fileCols},
	{cmd: "workspace-file opened", route: "POST /files/nodes/{node}/open", short: "Record that you opened a file"},

	// Initiatives.
	{cmd: "initiative list", route: "GET /initiatives", short: "List initiatives", flags: "?status,?owner=owner_id," + cursorFlags, cols: "title:TITLE,status:STATUS,importance:PRIORITY,id:ID"},
	{cmd: "initiative view", route: "GET /initiatives/{initiative}", short: "Show an initiative"},
	{cmd: "initiative create", route: "POST /initiatives", short: "Create an initiative", flags: "title!," + initiativeBody},
	{cmd: "initiative edit", route: "PATCH /initiatives/{initiative}", short: "Change an initiative", flags: "title," + initiativeBody},
	{cmd: "initiative delete", route: "DELETE /initiatives/{initiative}", short: "Delete an initiative"},
	{cmd: "initiative tasks", route: "GET /initiatives/{initiative}/tasks", short: "Tasks of an initiative", flags: cursorFlags},
	{cmd: "initiative project add", route: "PUT /initiatives/{initiative}/projects/{project}", short: "Add a project"},
	{cmd: "initiative project remove", route: "DELETE /initiatives/{initiative}/projects/{project}", short: "Remove a project"},
	{cmd: "initiative task add", route: "PUT /initiatives/{initiative}/projects/{project}/tasks/{task}", short: "Add a task"},
	{cmd: "initiative task remove", route: "DELETE /initiatives/{initiative}/tasks/{id}", short: "Remove a task"},

	// Agents.
	{cmd: "agent list", route: "GET /projects/{project}/agents", short: "List project agents", flags: cursorFlags, cols: agentCols},
	{cmd: "agent view", route: "GET /projects/{project}/agents/{agent}", short: "Show an agent"},
	{cmd: "agent create", route: "POST /projects/{project}/agents", short: "Create an agent", flags: "name!,handle!," + agentFields + "," + agentType + "," + agentCLI + "," + agentPlace + ",role=role_ids:roles!"},
	{cmd: "agent edit", route: "PATCH /projects/{project}/agents/{agent}", short: "Change an agent", flags: "name,handle," + agentFields + "," + agentCLI + "," + agentPlace + "," + agentReach},
	{cmd: "agent delete", route: "DELETE /projects/{project}/agents/{agent}", short: "Delete an agent"},
	{cmd: "agent activity", route: "GET /projects/{project}/agents/{agent}/activities", short: "What an agent did", flags: "?search,?after=created_after,?before=created_before," + cursorFlags, cols: activityCols},
	{cmd: "agent status", route: "GET /projects/{project}/agents/{agent}/acp-bridge-status", short: "Whether an ACP agent's bridge is connected"},
	{cmd: "agent cli-login verify", route: "POST /projects/{project}/agents/{agent}/verify-cli-login", short: "Check a CLI agent's login"},
	{cmd: "agent avatar remove", route: "DELETE /projects/{project}/agents/{agent}/avatar", short: "Remove an agent's picture"},
	{cmd: "agent mcp-server list", route: "GET /projects/{project}/agents/{agent}/mcp-servers", short: "MCP servers of an agent", cols: "server_name:NAME,transport:TRANSPORT,is_enabled:ENABLED,id:ID"},
	{cmd: "agent mcp-server add", route: "POST /projects/{project}/agents/{agent}/mcp-servers", short: "Add an MCP server", flags: "name=server_name!,transport!,command,args:ss,url,env:j,headers:j"},
	{cmd: "agent mcp-server edit", route: "PATCH /projects/{project}/agents/{agent}/mcp-servers/{server}", short: "Change an MCP server", flags: "command,args:ss,url,env:j,headers:j,enabled=is_enabled:b"},
	{cmd: "agent mcp-server remove", route: "DELETE /projects/{project}/agents/{agent}/mcp-servers/{server}", short: "Remove an MCP server"},
	{cmd: "agent skill list", route: "GET /projects/{project}/agents/{agent}/skills", short: "Skills of an agent", cols: "skill_name:NAME,skill_source:SOURCE,is_enabled:ENABLED,id:ID"},
	{cmd: "agent skill add", route: "POST /projects/{project}/agents/{agent}/skills", short: "Add a skill", flags: "name=skill_name!,source=skill_source!,content=skill_content:text,url=source_url,triggers:ss"},
	{cmd: "agent skill edit", route: "PATCH /projects/{project}/agents/{agent}/skills/{skill}", short: "Change a skill", flags: "content=skill_content:text,triggers:ss,enabled=is_enabled:b"},
	{cmd: "agent skill remove", route: "DELETE /projects/{project}/agents/{agent}/skills/{skill}", short: "Remove a skill"},
	{cmd: "agent env list", route: "GET /projects/{project}/agents/{agent}/env-vars", short: "Environment variables of an agent", cols: "key:KEY,id:ID"},
	{cmd: "agent env add", route: "POST /projects/{project}/agents/{agent}/env-vars", short: "Add a variable", flags: "key!,value!"},
	{cmd: "agent env edit", route: "PATCH /projects/{project}/agents/{agent}/env-vars/{var}", short: "Change a variable", flags: "value!"},
	{cmd: "agent env remove", route: "DELETE /projects/{project}/agents/{agent}/env-vars/{var}", short: "Remove a variable"},
	{cmd: "agent git triggers", route: "GET /projects/{project}/agents/{agent}/git/triggers", short: "Git events that start the agent"},
	{cmd: "agent git trigger set", route: "PUT /projects/{project}/agents/{agent}/git/triggers/{kind}", short: "Turn a Git trigger on or off", flags: "enabled:b!,config:j",
		current: &current{from: "/projects/{project}/agents/{agent}/git/triggers", pick: "kind={kind}", keep: []string{"config"}}},
	{cmd: "agent git identity view", route: "GET /projects/{project}/agents/{agent}/git/identity", short: "The agent's Git identity"},
	{cmd: "agent git identity setup", route: "POST /projects/{project}/agents/{agent}/git/identity/setup", short: "Start setting up a Git identity", flags: "provider=provider_id!,host,return-url=return_url,params:j"},
	{cmd: "agent git identity delete", route: "DELETE /projects/{project}/agents/{agent}/git/identity", short: "Remove the Git identity", flags: "?provider=provider_id!"},
	{cmd: "agent git identity access", route: "POST /projects/{project}/agents/{agent}/git/identity/access/begin", short: "Give the identity access to an owner", flags: "provider=provider_id!,owner!,return-url=return_url"},

	// Chat and conversations in a project.
	{cmd: "chat resolve-agent", route: "POST /projects/{project}/agents/resolve-auto", short: "Which agent would answer a message", flags: "message:text!"},
	{cmd: "chat list", route: "GET /projects/{project}/agents/{agent}/chat-sessions", short: "Your chats with an agent", cols: chatCols},
	{cmd: "chat start", route: "POST /projects/{project}/agents/{agent}/chat-sessions", short: "Start a chat with an agent", flags: startBody},
	{cmd: "chat send", route: "POST /projects/{project}/agents/{agent}/chat-sessions/{session}/messages", short: "Send a message in a chat", flags: chatBody},
	{cmd: "conversation list", route: "GET /projects/{project}/conversations", short: "List conversations", flags: convFilter, cols: convCols},
	{cmd: "conversation view", route: "GET /projects/{project}/conversations/{conversation}", short: "Show a conversation"},
	{cmd: "conversation events", route: "GET /projects/{project}/conversations/{conversation}/events", short: "Messages and tool calls", flags: eventFlags, cols: eventCols},
	{cmd: "conversation send", route: "POST /projects/{project}/conversations/{conversation}/messages", short: "Reply in a conversation", flags: chatBody},
	{cmd: "conversation stop", route: "POST /projects/{project}/conversations/{conversation}/stop", short: "Stop a conversation"},
	{cmd: "conversation pause", route: "POST /projects/{project}/conversations/{conversation}/pause", short: "Interrupt the current turn"},
	{cmd: "conversation retry", route: "POST /projects/{project}/conversations/{conversation}/retry", short: "Run a failed conversation again"},
	{cmd: "conversation keep-alive", route: "POST /projects/{project}/conversations/{conversation}/heartbeat", short: "Keep its sandbox running"},
	{cmd: "conversation rename", route: "PATCH /projects/{project}/conversations/{conversation}", short: "Rename a conversation", flags: "title!"},
	{cmd: "conversation delete", route: "DELETE /projects/{project}/conversations/{conversation}", short: "Delete a conversation"},

	// Chat with global agents, outside a project.
	{cmd: "global-chat agents", route: "GET /agents", short: "Global agents you can pick", flags: "?chattable:b," + cursorFlags, cols: agentCols},
	{cmd: "global-chat resolve-agent", route: "POST /agents/resolve-auto", short: "Which agent would answer a message", flags: "message:text!"},
	{cmd: "global-chat list", route: "GET /agents/{agent}/chat-sessions", short: "Your chats with a global agent", cols: chatCols},
	{cmd: "global-chat start", route: "POST /agents/{agent}/chat-sessions", short: "Start a chat", flags: startBody},
	{cmd: "global-chat send", route: "POST /agents/chat-sessions/{session}/messages", short: "Send a message", flags: chatBody},
	{cmd: "global-chat conversations", route: "GET /agents/conversations", short: "Your conversations", flags: convFilter, cols: convCols},
	{cmd: "global-chat view", route: "GET /agents/conversations/{conversation}", short: "Show a conversation"},
	{cmd: "global-chat events", route: "GET /agents/conversations/{conversation}/events", short: "Messages and tool calls", flags: eventFlags, cols: eventCols},
	{cmd: "global-chat reply", route: "POST /agents/conversations/{conversation}/messages", short: "Reply in a conversation", flags: chatBody},
	{cmd: "global-chat stop", route: "POST /agents/conversations/{conversation}/stop", short: "Stop a conversation"},
	{cmd: "global-chat pause", route: "POST /agents/conversations/{conversation}/pause", short: "Interrupt the current turn"},
	{cmd: "global-chat keep-alive", route: "POST /agents/conversations/{conversation}/heartbeat", short: "Keep its sandbox running"},
	{cmd: "global-chat rename", route: "PATCH /agents/conversations/{conversation}", short: "Rename a conversation", flags: "title!"},
	{cmd: "global-chat delete", route: "DELETE /agents/conversations/{conversation}", short: "Delete a conversation"},

	// What an agent reads about itself.
	{cmd: "self permissions", route: "GET /agents/me/global-permissions", short: "The signed-in agent's global permissions"},
	{cmd: "self projects", route: "GET /agents/me/projects", short: "Projects the signed-in agent is in"},
	{cmd: "self conversation", route: "GET /agents/me/conversations/{conversation}", short: "A conversation the agent can read"},
	{cmd: "self events", route: "GET /agents/me/conversations/{conversation}/events", short: "Its messages", flags: eventFlags, cols: eventCols},

	{cmd: "catalog llm-models", route: "GET /agents/llm-models", short: "Models agents can use"},
	{cmd: "catalog skill-templates", route: "GET /agents/skill-templates", short: "Skills an agent can start from"},
	{cmd: "catalog skills", route: "GET /skills", short: "Skills for coding CLIs", flags: "?target"},

	// Environments.
	{cmd: "environment config", route: "GET /environments/config", short: "Preview domain and SSH host"},
	{cmd: "environment list", route: "GET /projects/{project}/environments", short: "List environments", flags: cursorFlags, cols: "name:NAME,status:STATUS,id:ID"},
	{cmd: "environment view", route: "GET /projects/{project}/environments/{environment}", short: "Show an environment"},
	{cmd: "environment create", route: "POST /projects/{project}/environments", short: "Create an environment", flags: "name!,image,cpu=cpu_limit,memory=memory_limit,disk-gb=disk_limit_gb:i,docker=docker_enabled:b"},
	{cmd: "environment edit", route: "PATCH /projects/{project}/environments/{environment}", short: "Change an environment", flags: "name,idle-timeout-minutes:i"},
	{cmd: "environment delete", route: "DELETE /projects/{project}/environments/{environment}", short: "Delete an environment"},
	{cmd: "environment start", route: "POST /projects/{project}/environments/{environment}/start", short: "Start it"},
	{cmd: "environment stop", route: "POST /projects/{project}/environments/{environment}/stop", short: "Stop it"},
	{cmd: "environment restart", route: "POST /projects/{project}/environments/{environment}/restart", short: "Restart it"},
	{cmd: "environment keep-alive", route: "POST /projects/{project}/environments/{environment}/heartbeat", short: "Keep it running"},
	{cmd: "environment cli-login verify", route: "POST /projects/{project}/environments/{environment}/verify-cli-login", short: "Check a coding CLI's login", flags: "?provider=cli_provider!"},
	{cmd: "environment browse", route: "GET /projects/{project}/environments/{environment}/browse", short: "List a directory", flags: "?path"},
	{cmd: "environment folder list", route: "GET /projects/{project}/environments/{environment}/folders", short: "Working folders", flags: cursorFlags, cols: "path:PATH,id:ID"},
	{cmd: "environment folder add", route: "POST /projects/{project}/environments/{environment}/folders", short: "Add a folder", flags: "path!"},
	{cmd: "environment folder remove", route: "DELETE /projects/{project}/environments/{environment}/folders/{folder}", short: "Remove a folder"},
	{cmd: "environment ssh-key list", route: "GET /projects/{project}/environments/{environment}/ssh-keys", short: "SSH keys", flags: cursorFlags, cols: "label:LABEL,fingerprint:FINGERPRINT,id:ID"},
	{cmd: "environment ssh-key add", route: "POST /projects/{project}/environments/{environment}/ssh-keys", short: "Add a public key", flags: "label!,key=public_key:text!"},
	{cmd: "environment ssh-key remove", route: "DELETE /projects/{project}/environments/{environment}/ssh-keys/{sshkey}", short: "Remove a key"},
	{cmd: "environment port list", route: "GET /projects/{project}/environments/{environment}/port-forwards", short: "Forwarded ports", flags: cursorFlags, cols: "label:LABEL,container_port:PORT,host_port:HOST PORT,id:ID"},
	{cmd: "environment port view", route: "GET /projects/{project}/environments/{environment}/port-forwards/{port}", short: "Show a port forward"},
	{cmd: "environment port add", route: "POST /projects/{project}/environments/{environment}/port-forwards", short: "Forward a port", flags: "label!,port=container_port:i!"},
	{cmd: "environment port remove", route: "DELETE /projects/{project}/environments/{environment}/port-forwards/{port}", short: "Stop forwarding"},
	{cmd: "environment port resolve", route: "GET /port-forwards/resolve", short: "What a preview address points to", flags: "?host-port=host_port:i!"},

	// Page annotations.
	{cmd: "annotation list", route: "GET /projects/{project}/annotations", short: "Annotations of the project", flags: "?status,?search,?environment=environment_id:environment,?port-forward=port_forward_id," + cursorFlags, cols: "body:BODY,status:STATUS,page_path:PAGE,id:ID"},
	{cmd: "annotation view", route: "GET /projects/{project}/annotations/{annotation}", short: "Show an annotation"},
	{cmd: "annotation port list", route: "GET /projects/{project}/environments/{environment}/port-forwards/{port}/annotations", short: "Annotations of a preview", flags: "?page-path=page_path", cols: "body:BODY,status:STATUS,page_path:PAGE,id:ID"},
	{cmd: "annotation port view", route: "GET /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}", short: "Show an annotation"},
	{cmd: "annotation port create", route: "POST /projects/{project}/environments/{environment}/port-forwards/{port}/annotations", short: "Annotate a page", flags: "page-path!,selector=element_selector!,box=bounding_box:j,snapshot=element_snapshot:j,body:text!,screenshot=screenshot_file_id"},
	{cmd: "annotation comment", route: "POST /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}/comments", short: "Comment on an annotation", flags: "body:text!"},
	{cmd: "annotation resolve", route: "PATCH /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}/resolve", short: "Resolve it"},
	{cmd: "annotation reopen", route: "PATCH /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}/reopen", short: "Reopen it"},
	{cmd: "annotation create-task", route: "POST /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}/create-task", short: "Turn it into a task", flags: "type=task_type_id:tasktype,status=status_id:status,assignee=assignee_ids:members"},
	{cmd: "annotation screenshot url", route: "GET /projects/{project}/environments/{environment}/port-forwards/{port}/annotations/{annotation}/screenshot-url", short: "Link to the screenshot"},

	// Git.
	{cmd: "git provider list", route: "GET /projects/{project}/git/providers", short: "Git providers you can link", cols: providerCols},
	{cmd: "git connection list", route: "GET /projects/{project}/git/connections", short: "Connections of the project", cols: connectionCols},
	{cmd: "git connection setup", route: "POST /projects/{project}/git/connections/setup", short: "Start connecting a provider", flags: "provider=provider_id!,host,return-url=return_url,params:j"},
	{cmd: "git connection complete", route: "POST /projects/{project}/git/connections/setup/complete", short: "Finish connecting", flags: "state!,params:j"},
	{cmd: "git connection delete", route: "DELETE /projects/{project}/git/connections/{identity}", short: "Remove a connection"},
	{cmd: "git connection repos", route: "GET /projects/{project}/git/connections/{identity}/repositories", short: "Repositories a connection can see", flags: "?search=q,?cursor", cols: "full_path:REPOSITORY,default_branch:BRANCH,private:PRIVATE"},
	{cmd: "git access begin", route: "POST /projects/{project}/git/access/begin", short: "Ask for access to an owner", flags: "provider=provider_id!,host,owner!,return-url=return_url,identity=identity_id"},
	{cmd: "git access complete", route: "POST /projects/{project}/git/access/complete", short: "Finish asking", flags: "state!,params:j"},
	{cmd: "git settings view", route: "GET /projects/{project}/git/settings", short: "Git automation settings"},
	{cmd: "git settings set", route: "PUT /projects/{project}/git/settings", short: "Change them", flags: "responder=default_responder_agent_id:agent,paused:b,min-actor-permission=min_actor_permission",
		current: &current{from: "/projects/{project}/git/settings", keep: []string{"default_responder_agent_id", "paused", "min_actor_permission"}}},
	{cmd: "git runs", route: "GET /projects/{project}/git/runs", short: "Agent runs started by Git events", flags: "?limit:i", cols: "trigger:TRIGGER,repository:REPOSITORY,subject_number:NUMBER,status:STATUS,id:ID"},

	{cmd: "repo list", route: "GET /projects/{project}/git/repositories", short: "Linked repositories", cols: "full_path:REPOSITORY,provider_id:PROVIDER,id:ID"},
	{cmd: "repo link", route: "POST /projects/{project}/git/repositories", short: "Link a repository", flags: "provider=provider_id!,host,path=path_or_url!,identity=identity_id,description"},
	{cmd: "repo edit", route: "PATCH /projects/{project}/git/repositories/{repo}", short: "Change its description", flags: "description!"},
	{cmd: "repo unlink", route: "DELETE /projects/{project}/git/repositories/{repo}", short: "Unlink a repository"},
	{cmd: "repo webhook", route: "POST /projects/{project}/git/repositories/{repo}/webhook", short: "Register its webhook"},
	{cmd: "repo reconnect", route: "POST /projects/{project}/git/repositories/{repo}/reconnect", short: "Use another connection", flags: "identity=identity_id"},
	{cmd: "repo credential read", route: "POST /projects/{project}/git/repositories/{repo}/credential/read", short: "A short-lived read credential"},
	{cmd: "repo credential write", route: "POST /projects/{project}/git/repositories/{repo}/credential/write", short: "A short-lived push credential"},
	{cmd: "repo file", route: "GET /projects/{project}/git/repositories/{repo}/files", short: "Read a file of the repository", flags: "?path!,?ref", base64: "content"},
	{cmd: "repo search", route: "GET /projects/{project}/git/repositories/{repo}/code-search", short: "Search the code", flags: "?q!", cols: "path:PATH,line:LINE,snippet:TEXT"},

	{cmd: "pr open", route: "POST /projects/{project}/git/repositories/{repo}/change-requests", short: "Open a pull request", flags: "title!,body:text,head!,base!,draft:b,label=labels:ss,reviewer=reviewers:ss"},
	{cmd: "pr view", route: "GET /projects/{project}/git/repositories/{repo}/change-requests/{number}", short: "Show a pull request"},
	{cmd: "pr edit", route: "PATCH /projects/{project}/git/repositories/{repo}/change-requests/{number}", short: "Change a pull request", flags: "title,body:text,draft:b,state"},
	{cmd: "pr files", route: "GET /projects/{project}/git/repositories/{repo}/change-requests/{number}/files", short: "Changed files", flags: "?cursor", cols: "path:PATH,status:STATUS,additions:ADDED,deletions:REMOVED"},
	{cmd: "pr diff", route: "GET /projects/{project}/git/repositories/{repo}/change-requests/{number}/diff", short: "The diff", flags: "?path", text: "text"},
	{cmd: "pr threads", route: "GET /projects/{project}/git/repositories/{repo}/change-requests/{number}/threads", short: "Review threads", flags: "?cursor", cols: "path:PATH,line:LINE,resolved:RESOLVED,id:ID"},
	{cmd: "pr reviews", route: "GET /projects/{project}/git/repositories/{repo}/change-requests/{number}/reviews", short: "Reviews", flags: "?cursor", cols: "author:BY,state:STATE,body:BODY,id:ID"},
	{cmd: "pr review", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/reviews", short: "Submit a review", flags: "verdict!,summary:text,comments:j,head-sha=head_sha"},
	{cmd: "pr approve", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/approvals", short: "Approve"},
	{cmd: "pr merge", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/merge", short: "Merge", flags: "method,head-sha=expected_head_sha"},
	{cmd: "pr request-review", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/reviewers", short: "Ask for reviews", flags: "login=logins:ss!"},
	{cmd: "pr reply", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/threads/{thread}/replies", short: "Reply to a thread", flags: "body:text!"},
	{cmd: "pr resolve", route: "POST /projects/{project}/git/repositories/{repo}/change-requests/{number}/threads/{thread}/resolution", short: "Resolve or reopen a thread", flags: "resolved:b!"},
	{cmd: "pr checks", route: "GET /projects/{project}/git/repositories/{repo}/checks", short: "Checks of a ref", flags: "?ref,?change-request=change_request", cols: "name:NAME,state:STATE,required:REQUIRED,id:ID"},
	{cmd: "pr check-logs", route: "GET /projects/{project}/git/repositories/{repo}/checks/{check}/logs", short: "Log of a check", text: "text"},
	{cmd: "pr rerun", route: "POST /projects/{project}/git/repositories/{repo}/checks/rerun", short: "Run checks again", flags: "ref,check=check_id"},
	{cmd: "issue list", route: "GET /projects/{project}/git/repositories/{repo}/issues", short: "Issues at the provider", flags: "?state,?cursor", cols: "number:NUMBER,title:TITLE,state:STATE"},
	{cmd: "issue view", route: "GET /projects/{project}/git/repositories/{repo}/issues/{number}", short: "Show an issue"},
	{cmd: "repo comments", route: "GET /projects/{project}/git/repositories/{repo}/subjects/{kind}/{number}/comments", short: "Comments (kind: issue or change_request)", flags: "?cursor", cols: "author:BY,body:BODY,id:ID"},
	{cmd: "repo comment", route: "POST /projects/{project}/git/repositories/{repo}/subjects/{kind}/{number}/comments", short: "Comment", flags: "body:text!"},
	{cmd: "repo label", route: "POST /projects/{project}/git/repositories/{repo}/subjects/{kind}/{number}/labels", short: "Add labels", flags: "label=labels:ss!"},
	{cmd: "repo assign", route: "PUT /projects/{project}/git/repositories/{repo}/subjects/{kind}/{number}/assignees", short: "Set assignees", flags: "login=logins:ss!"},

	// Exports.
	{cmd: "export request", route: "POST /projects/{project}/exports", short: "Ask for a project export"},
	{cmd: "export list", route: "GET /projects/{project}/exports", short: "List exports", flags: pageFlags, cols: "created_at:CREATED,status:STATUS,id:ID"},
	{cmd: "export view", route: "GET /projects/{project}/exports/{export}", short: "Show an export"},
	{cmd: "export download", route: "GET /projects/{project}/exports/{export}/download", short: "Download it (use -o)"},

	// Your account.
	{cmd: "profile view", route: "GET /users/me", short: "Who you are"},
	{cmd: "profile edit", route: "PATCH /users/me", short: "Change your name or email", flags: "name=full_name,email",
		current: &current{from: "/users/me", keep: []string{"full_name"}}},
	{cmd: "profile permissions", route: "GET /users/me/global-permissions", short: "Your global permissions"},
	{cmd: "profile avatar remove", route: "DELETE /users/me/avatar", short: "Remove your picture"},
	{cmd: "notification list", route: "GET /users/me/notifications", short: "Your notifications", flags: cursorFlags, cols: "created_at:WHEN,type:TYPE,actor_full_name:FROM,task_title:TASK,read_at:READ,id:ID"},
	{cmd: "notification read", route: "PATCH /users/me/notifications/{notification}/read", short: "Mark one as read"},
	{cmd: "notification read-all", route: "POST /users/me/notifications/read-all", short: "Mark all as read"},
	{cmd: "notification settings", route: "GET /users/me/push", short: "Push notification settings"},
	{cmd: "notification set", route: "PUT /users/me/push/preferences", short: "Change a preference", flags: "type!,enabled:b!"},
	{cmd: "notification dnd", route: "PUT /users/me/push/do-not-disturb", short: "Do not disturb", flags: "until:date,indefinite:b"},

	// Public.
	{cmd: "server health", route: "GET /api/healthz", short: "Whether the server is up"},
	{cmd: "server version", route: "GET /version", short: "Server version and updates"},
	{cmd: "server releases", route: "GET /releases", short: "Release notes"},
	{cmd: "server branding", route: "GET /branding", short: "Workspace name and colours"},
	{cmd: "plugin list", route: "GET /plugins", short: "Enabled plugins", cols: "name:NAME,version:VERSION,enabled:ENABLED,id:ID"},

	// Administration.
	{cmd: "admin user list", route: "GET /admin/users", short: "List users", flags: "?search,?role," + pageFlags, cols: "username:USERNAME,full_name:NAME,email:EMAIL,id:ID"},
	{cmd: "admin user scroll", route: "GET /admin/users/cursor", short: "List users by cursor", flags: "?search,?role," + cursorFlags},
	{cmd: "admin user view", route: "GET /admin/users/{user}", short: "Show a user"},
	{cmd: "admin user create", route: "POST /admin/users", short: "Create a user", flags: "username!,password!,name=full_name!,email"},
	{cmd: "admin user edit", route: "PATCH /admin/users/{user}", short: "Change a user", flags: "name=full_name,email"},
	{cmd: "admin user delete", route: "DELETE /admin/users/{user}", short: "Delete a user"},
	{cmd: "admin user reset-password", route: "PATCH /admin/users/{user}/password", short: "Set a user's password", flags: "new-password!"},
	{cmd: "admin user roles", route: "GET /admin/users/{user}/roles", short: "Roles of a user"},
	{cmd: "admin user set-roles", route: "PUT /admin/users/{user}/roles", short: "Replace them", flags: "role=role_ids:roles!"},
	{cmd: "admin user networks", route: "GET /admin/users/{user}/allowed-cidrs", short: "Networks a user may sign in from"},
	{cmd: "admin user set-networks", route: "PUT /admin/users/{user}/allowed-cidrs", short: "Replace them", flags: "cidr=allowed_cidrs:ss!"},
	{cmd: "admin user reset-mfa", route: "DELETE /admin/users/{user}/mfa", short: "Remove a user's second factors"},

	{cmd: "admin role list", route: "GET /admin/roles", short: "List global roles", flags: cursorFlags, cols: "name:NAME,description:DESCRIPTION,id:ID"},
	{cmd: "admin role view", route: "GET /admin/roles/{role}", short: "Show a role"},
	{cmd: "admin role create", route: "POST /admin/roles", short: "Create a role", flags: roleBody},
	{cmd: "admin role edit", route: "PUT /admin/roles/{role}", short: "Change a role", flags: "name,description,policy:j",
		current: &current{from: "/admin/roles/{role}", keep: roleFields}},
	{cmd: "admin role delete", route: "DELETE /admin/roles/{role}", short: "Delete a role"},
	{cmd: "admin role set-default", route: "PUT /admin/roles/{role}/default", short: "Give it to new users"},
	{cmd: "admin role actions", route: "GET /roles/actions", short: "Actions a role can grant"},
	{cmd: "admin role attributes", route: "GET /roles/attribute-schema", short: "Attributes a condition can use"},
	{cmd: "admin role validate", route: "POST /roles/validate", short: "Check a policy", flags: "policy:j!"},
	{cmd: "admin role simulate", route: "POST /roles/simulate", short: "What a policy would allow", flags: "policy:j,principal:j,action!,resource!,attributes:j"},

	{cmd: "admin service-account list", route: "GET /admin/service-accounts", short: "List service accounts", flags: cursorFlags, cols: "name:NAME,description:DESCRIPTION,id:ID"},
	{cmd: "admin service-account view", route: "GET /admin/service-accounts/{account}", short: "Show one"},
	{cmd: "admin service-account create", route: "POST /admin/service-accounts", short: "Create one", flags: "name!,description"},
	{cmd: "admin service-account edit", route: "PATCH /admin/service-accounts/{account}", short: "Change one", flags: "name,description"},
	{cmd: "admin service-account delete", route: "DELETE /admin/service-accounts/{account}", short: "Delete one"},
	{cmd: "admin service-account roles", route: "GET /admin/service-accounts/{account}/roles", short: "Its roles"},
	{cmd: "admin service-account set-roles", route: "PUT /admin/service-accounts/{account}/roles", short: "Replace them", flags: "role=role_ids:roles!"},
	{cmd: "admin service-account avatar remove", route: "DELETE /admin/service-accounts/{account}/avatar", short: "Remove its picture"},

	{cmd: "admin agent list", route: "GET /admin/agents", short: "List global agents", flags: cursorFlags, cols: agentCols},
	{cmd: "admin agent view", route: "GET /admin/agents/{agent}", short: "Show a global agent"},
	{cmd: "admin agent create", route: "POST /admin/agents", short: "Create a global agent", flags: "name!,handle!," + agentFields + "," + agentType + "," + agentReach},
	{cmd: "admin agent edit", route: "PATCH /admin/agents/{agent}", short: "Change one", flags: "name,handle," + agentFields + "," + agentCLI + "," + agentPlace + "," + agentReach},
	{cmd: "admin agent delete", route: "DELETE /admin/agents/{agent}", short: "Delete one"},
	{cmd: "admin agent roles", route: "GET /admin/agents/{agent}/roles", short: "Its global roles"},
	{cmd: "admin agent set-roles", route: "PUT /admin/agents/{agent}/roles", short: "Replace them", flags: "role=role_ids:roles!"},
	{cmd: "admin agent status", route: "GET /admin/agents/{agent}/acp-bridge-status", short: "Whether its bridge is connected"},
	{cmd: "admin agent avatar remove", route: "DELETE /admin/agents/{agent}/avatar", short: "Remove its picture"},
	{cmd: "admin agent mcp-server list", route: "GET /admin/agents/{agent}/mcp-servers", short: "MCP servers", cols: "server_name:NAME,transport:TRANSPORT,is_enabled:ENABLED,id:ID"},
	{cmd: "admin agent mcp-server add", route: "POST /admin/agents/{agent}/mcp-servers", short: "Add one", flags: "name=server_name!,transport!,command,args:ss,url,env:j,headers:j"},
	{cmd: "admin agent mcp-server edit", route: "PATCH /admin/agents/{agent}/mcp-servers/{server}", short: "Change one", flags: "command,args:ss,url,env:j,headers:j,enabled=is_enabled:b"},
	{cmd: "admin agent mcp-server remove", route: "DELETE /admin/agents/{agent}/mcp-servers/{server}", short: "Remove one"},
	{cmd: "admin agent skill list", route: "GET /admin/agents/{agent}/skills", short: "Skills", cols: "skill_name:NAME,skill_source:SOURCE,is_enabled:ENABLED,id:ID"},
	{cmd: "admin agent skill add", route: "POST /admin/agents/{agent}/skills", short: "Add one", flags: "name=skill_name!,source=skill_source!,content=skill_content:text,url=source_url,triggers:ss"},
	{cmd: "admin agent skill edit", route: "PATCH /admin/agents/{agent}/skills/{skill}", short: "Change one", flags: "content=skill_content:text,triggers:ss,enabled=is_enabled:b"},
	{cmd: "admin agent skill remove", route: "DELETE /admin/agents/{agent}/skills/{skill}", short: "Remove one"},
	{cmd: "admin agent env list", route: "GET /admin/agents/{agent}/env-vars", short: "Environment variables", cols: "key:KEY,id:ID"},
	{cmd: "admin agent env add", route: "POST /admin/agents/{agent}/env-vars", short: "Add one", flags: "key!,value!"},
	{cmd: "admin agent env edit", route: "PATCH /admin/agents/{agent}/env-vars/{var}", short: "Change one", flags: "value!"},
	{cmd: "admin agent env remove", route: "DELETE /admin/agents/{agent}/env-vars/{var}", short: "Remove one"},

	{cmd: "admin git provider list", route: "GET /git/providers", short: "Git providers", cols: providerCols},
	{cmd: "admin git identity list", route: "GET /git/identities", short: "Workspace Git connections", cols: connectionCols},
	{cmd: "admin git identity setup", route: "POST /git/identities/setup", short: "Start a connection", flags: "provider=provider_id!,host,return-url=return_url,params:j"},
	{cmd: "admin git identity complete", route: "POST /git/identities/setup/complete", short: "Finish it", flags: "state!,params:j"},
	{cmd: "admin git identity delete", route: "DELETE /git/identities/{identity}", short: "Remove one"},

	{cmd: "admin settings edit", route: "PATCH /admin/settings", short: "Change workspace settings", flags: "brand-name,primary-color-light,primary-color-dark,feedback=feedback_enabled:b"},
	{cmd: "admin settings logo remove", route: "DELETE /admin/settings/logo/avatar", short: "Remove the logo"},
	{cmd: "admin settings favicon remove", route: "DELETE /admin/settings/favicon/avatar", short: "Remove the favicon"},
	{cmd: "admin oauth redirects view", route: "GET /admin/settings/oauth-redirect-uri-allowlist", short: "Allowed OAuth redirect URIs"},
	{cmd: "admin oauth redirects set", route: "PUT /admin/settings/oauth-redirect-uri-allowlist", short: "Replace them", flags: "uri=redirect_uri_allowlist:ss!"},
	{cmd: "admin oauth redirects reset", route: "DELETE /admin/settings/oauth-redirect-uri-allowlist", short: "Back to the server's defaults"},
	{cmd: "admin security view", route: "GET /admin/auth-security", short: "Sign-in policy"},
	{cmd: "admin security set", route: "PUT /admin/auth-security", short: "Change the sign-in policy (-f or --data)",
		current: &current{from: "/admin/auth-security", keep: []string{"privileged_roles", "require_mfa", "ip_allow_list", "sso_only"}}},
	{cmd: "admin sso list", route: "GET /admin/sso/providers", short: "Single sign-on providers", cols: "slug:SLUG,display_name:NAME,enabled:ENABLED,id:ID"},
	{cmd: "admin sso create", route: "POST /admin/sso/providers", short: "Add a provider", flags: ssoBody},
	{cmd: "admin sso edit", route: "PUT /admin/sso/providers/{provider}", short: "Change a provider", flags: ssoBody,
		current: &current{from: "/admin/sso/providers", pick: "id={provider}", keep: ssoFields}},
	{cmd: "admin sso delete", route: "DELETE /admin/sso/providers/{provider}", short: "Remove a provider"},
	{cmd: "admin notification health", route: "GET /admin/notifications/health", short: "Push delivery health"},

	{cmd: "admin plugin marketplace", route: "GET /admin/plugins/marketplace", short: "Plugins you can install"},
	{cmd: "admin plugin install", route: "POST /admin/plugins/marketplace/install", short: "Install from the marketplace", flags: "name!,enabled:b,approve=approved_config_keys:ss"},
	{cmd: "admin plugin install-manifest", route: "POST /admin/plugins", short: "Install from a manifest", flags: "name!,version!,manifest:j!,enabled:b,approve=approved_config_keys:ss"},
	{cmd: "admin plugin upgrade", route: "POST /admin/plugins/{plugin}/upgrade", short: "Upgrade", flags: "approve=approved_config_keys:ss"},
	{cmd: "admin plugin edit", route: "PATCH /admin/plugins/{plugin}", short: "Enable, disable or change", flags: "version,manifest:j,enabled:b,approve=approved_config_keys:ss"},
	{cmd: "admin plugin delete", route: "DELETE /admin/plugins/{plugin}", short: "Uninstall"},
	{cmd: "admin plugin extension-settings", route: "PATCH /admin/plugin-extension-settings", short: "Order a plugin's extensions", flags: "plugin=plugin_id:plugin!,point=extension_point!,settings:j!"},
}
