package router

import (
	"net/http"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// guards builds the authorization middleware that routes are declared with.
// It is the one place that says what each kind of gate means, so a route reads
// as a statement of policy:
//
//	r.With(require.Project(iam.ActionSprintsWrite)).Post("/", h.CreateSprint)
//
// The rules every gate follows:
//
//   - A route declares everything its operation needs, right here in the
//     router; handlers never check permissions themselves.
//   - A gate requires ALL the actions it is given. An operation that
//     crosses two capabilities lists both — creating a project agent also
//     binds it to a project role, so it requires agents:write and
//     project.members:write. (Changing an existing member's roles is only
//     role assignment: roles:assign, checked per role, nothing else.)
//   - Every gate is decided by the IAM authorizer (package iam), each action
//     checked on the resource the gate names (see each gate). Role names
//     confer nothing.
//
// Every gate is wrapped in a gateHandler marker so route_coverage_test can
// tell, from the route table alone, that a route is gated and on which
// resource.
type guards struct {
	iam       *iam.Authorizer
	agentEnvs httpmw.AgentEnvironmentLookup
	// agentScopes tells whether a project agent is a global one.
	agentScopes httpmw.AgentScopeLookup
	sessionEnv  httpmw.SessionEnvironmentLookup
	// roles backs the account gates: the roles a request adds and removes, and
	// the default role.
	roles httpmw.RoleLookup
	// groupRoles reads the roles somebody holds in project groups.
	groupRoles httpmw.GroupRoleLookup
	// members resolves the reporter and assignees a task request names to principal ids.
	members httpmw.MemberPrincipalLookup
	// taskNumbers resolves GET /tasks/by-number/{n} to the task it names.
	taskNumbers httpmw.TaskNumberLookup
	// conversations resolves a conversation addressed by id alone to where it lives.
	conversations httpmw.ConversationLookup
	// chatSessions resolves a global chat session addressed by id alone to its agent.
	chatSessions httpmw.ChatSessionLookup
	// fileAreas tells which file manager nodes are in the Documentation subtree.
	fileAreas httpmw.FileAreaLookup
	// fileTasks tells which file manager nodes are in a task's folder.
	fileTasks httpmw.FileTaskLookup
	// docTrees reads what an operation on a documentation folder reaches.
	docTrees httpmw.DocTreeLookup
}

func newGuards(deps Deps) guards {
	return guards{
		iam: deps.IAM, agentEnvs: deps.AgentEnvironments, agentScopes: deps.AgentScopes,
		sessionEnv: deps.SessionEnvironments, roles: deps.Roles, groupRoles: deps.GroupRoles, members: deps.MemberPrincipals, taskNumbers: deps.TaskNumbers, conversations: deps.Conversations, chatSessions: deps.ChatSessions, fileAreas: deps.FileAreas, fileTasks: deps.FileTasks, docTrees: deps.DocTrees,
	}
}

// gateHandler marks a handler produced by a guards gate. It has no runtime
// effect (ServeHTTP is the wrapped gate's); it exists so the route coverage
// test can find every route's gate by applying each of the route's
// middlewares to a stub and looking for this type.
type gateHandler struct {
	http.Handler
	// resource is the resource template the gate authorizes against.
	resource string
}

func markGate(resource string, mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return gateHandler{Handler: mw(next), resource: resource}
	}
}

// Resource templates the gates report through gateHandler.
const (
	resProject      = "project/{projectId}"
	resAgent        = "project/{projectId}/agent/{agentId}"
	resTask         = "project/{projectId}/task/{taskId}"
	resDoc          = "project/{projectId}/doc/{docId}"
	resSprint       = "project/{projectId}/sprint/{sprintId}"
	resView         = "project/{projectId}/view/{viewId}"
	resWorkflow     = "project/{projectId}/workflow/{automationId}"
	resConversation = "project/{projectId}/conversation/{conversationId}"
	// resConversationByID: the agent API and the global chat routes address a
	// conversation by id alone, so its project (or, for a global chat, its
	// agent) comes from the conversation itself.
	resConversationByID = "project/{its project}/conversation/{conversationId}, or agent/{its agent} for a global chat"
	// resGlobalChatSession: a message to a global chat session names the
	// session only, so its agent comes from the session itself.
	resGlobalChatSession = "agent/{its agent} of the global chat session {sessionId}"
	resAnnotation        = "project/{projectId}/annotation/{annotationId}"

	// Request-attribute gates (see TaskCreate/TaskChange/DocCreate/DocChange):
	// they authorize the attribute values a request body sets.
	resTaskAttrs = "request attributes of a task create/update"
	resDocAttrs  = "request attributes of a document create/update"
	resViewAttrs = "request attributes of a view create (sprint from the query)"
	// resDocView: a document listing or create may name a note view
	// (view_id), whose notes then follow the view's own access.
	resDocView = "project/{projectId}/view/{view_id of the query or body}"
	// resFileDocsArea: a file manager request that touches the Documentation
	// subtree also needs the docs action on the project.
	resFileDocsArea = "project/{projectId} (docs action) when the node the request names is in Documentation"
	// resFileTask: a file manager request that changes what is in a task's folder
	// also needs the action on that task.
	resFileTask = "project/{projectId}/task/{task} when the node the request names is in the task's folder"
	// resFileIntoTask: moving a file into a task's folder shows it to whoever may
	// read the task, so it needs files:read as well.
	resFileIntoTask = "project/{projectId} (files:read) when a file moves into a task's folder it is not in yet"
	// resDocTree: an operation on a documentation folder (or a document a
	// folder operation could reach) is authorized on everything in it.
	resDocTree = "every document and folder in the documentation node the request acts on"
	// resViewReorderItems: a view reorder names its views in the body, and
	// each one is authorized individually.
	resViewReorderItems = "views named in view_ids of a view reorder"
	// resTaskPositionItems: a bulk task-position write names its tasks in the
	// body, and each one is authorized individually.
	resTaskPositionItems = "tasks named in the items of a bulk task-position update"
	// resTaskLinkTarget: a link request names the task at its other end in the
	// body, and it must be readable like the task in the path.
	resTaskLinkTarget = "task named in target_task_id of a task link"
	// resTaskBulkChange: a bulk task update names its tasks in task_ids, and
	// each one is authorized as a single update would be, attributes included.
	resTaskBulkChange = "tasks named in task_ids of a bulk task update, with the attributes it sets"
	// resTaskBulkItems: a bulk task delete names its tasks in task_ids, and
	// each one is authorized individually.
	resTaskBulkItems = "tasks named in task_ids of a bulk task delete"
	// resConfigBundleExport: a config-bundle export names its agents and
	// automations in the body, and each one is authorized individually.
	resConfigBundleExport = "agents and automations named in agent_ids and automation_ids of a config bundle export"
	// resConversationAgent and the two environments name what a conversation
	// route reaches beyond the conversation itself.
	resConversationAgent       = "project/{projectId}/agent/{agent of the conversation}"
	resConversationEnvironment = "project/{projectId}/environment/{environmentId of the conversation}"
	resRetryEnvironment        = "project/{projectId}/environment/{default environment of the conversation's agent}"
	resEnvironment             = "project/{projectId}/environment/{environmentId}"
	resPlatform                = "platform-root"
	// resChatEnvironment / resSessionEnvironment name the environment a chat
	// runs in, resolved from the request (see ChatEnvironment/SessionEnvironment).
	resChatEnvironment    = "project/{projectId}/environment/{environmentId from body, else the agent's default}"
	resSessionEnvironment = "project/{projectId}/environment/{environmentId of the session}"

	// Roles and attachments (see Roles*/Assign* gates below).
	resRoleCollection        = "role/*"
	resRole                  = "role/{roleId}"
	resProjectRoleCollection = "project/{projectId}/role/*"
	resProjectRole           = "project/{projectId}/role/{roleId}"
	resUser                  = "user/{userId}"
	resGlobalAgent           = "agent/{agentId}"
	resServiceAccount        = "service_account/{serviceAccountId}"
	resPlugin                = "plugin/{pluginId}"
	resPluginInBody          = "plugin/{plugin_id of the body}"
	resGitIdentity           = "git_identity/{identityId}"
	resInitiative            = "initiative/{initiativeId}"
	resProjectGroup          = "project_group/{groupId}"
	// Where a project is put (see ProjectCreate and ProjectMove).
	resProjectCreate = "project_group/{project_group_id of the body}, or project when it names none"
	resProjectMove   = "every role inside project/{projectId}, and project_group/{project_group_id of the body}"
	// resControl names the control gate (see Control).
	resControl     = "every role the account in the URL holds"
	resDefaultRole = "the default role"

	// resAssignRoles / resAssignProjectRoles name the assignment gates: roles:assign
	// is authorized on the resource of each role the request adds or removes.
	resAssignRoles        = "roles:assign on role/{roleId} for each role the request adds or removes"
	resAssignProjectRoles = "roles:assign on project/{projectId}/role/{roleId} for each role the request adds or removes"
	resAssignGroupRoles   = "roles:assign on project_group/{groupId}/role/{roleId} for each role the request adds or removes"
)

// Global requires permissions held at platform level: the admin surface
// (/admin/...) and every other route that isn't tied to one project. Each
// action is checked on its platform root (iam.PlatformRootFor: users ->
// user/*, roles -> role/*, settings -> settings, projects -> project, ...);
// an action with no platform root is checked on "*", so only "*" holders
// pass.
func (g guards) Global(actions ...iam.Action) func(http.Handler) http.Handler {
	checks := make([]httpmw.ActionCheck, len(actions))
	for i, a := range actions {
		checks[i] = httpmw.ActionCheck{Action: a, Resource: httpmw.StaticResource(iam.PlatformResource(a))}
	}
	return markGate(resPlatform, httpmw.RequireActions(g.iam, checks...))
}

// Project requires the actions on project/{projectId}. A platform role's named
// permissions only cover the platform roots, so they never reach into a
// project (GHSA-hjcj-373w-vq8m); "*" on "*" does.
func (g guards) Project(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resProject, g.actions(httpmw.ProjectResource("projectId"), actions))
}

// ProjectOrWorkspace gates the one route that shows a project itself
// (GET /projects/{projectId}). An authenticated caller is admitted by
// projects:read on the project collection ("project", the workspace-wide
// grant that also lists every project) or by the actions on
// project/{projectId}. It exists for that route only: opening a project's
// contents (tasks, documents, ...) never rides on the workspace-wide grant, so
// a Deny on a child, or an Allow limited to some children, always applies.
func (g guards) ProjectOrWorkspace(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resProject, httpmw.RequireAnyActions(g.iam,
		[]httpmw.ActionCheck{{Action: iam.ActionProjectsRead, Resource: httpmw.StaticResource("project")}},
		actionChecks(httpmw.ProjectResource("projectId"), actions),
	))
}

// ProjectEntity requires the actions on one entity inside the project:
// project/{projectId}/<kind>/{idParam}. A Deny on the entity, a role limited
// to some ids, and a condition on its attributes (a task's sprint, a
// document's folder) all apply, which a gate on the project alone cannot
// express. resource is the template reported to the coverage test.
func (g guards) ProjectEntity(kind, idParam, resource string, actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resource, g.actions(httpmw.ProjectChildResource("projectId", kind, idParam), actions))
}

// TaskCreate authorizes creating a task with the sprint, status, type,
// reporter (the caller by default) and assignees its body names. Declare it after the route's action gate.
func (g guards) TaskCreate() func(http.Handler) http.Handler {
	return markGate(resTaskAttrs, httpmw.RequireRequestAttrsFromRequest(g.iam, iam.ActionTasksWrite,
		httpmw.ProjectChildCollection("projectId", "task"), httpmw.TaskCreateAttrs(g.members), true))
}

// TaskChange authorizes an update of one task: when the body changes its
// sprint, status, type, reporter or assignees, the task must be allowed both before and
// after. Declare it after the route's action gate.
func (g guards) TaskChange() func(http.Handler) http.Handler {
	return markGate(resTaskAttrs, httpmw.RequireRequestAttrs(g.iam, iam.ActionTasksWrite,
		httpmw.ProjectChildResource("projectId", "task", "taskId"), httpmw.TaskAttrs(g.members), false))
}

// TaskPositionItems authorizes tasks:write on every task named in the items of
// a bulk task-position update. Declare it after the route's action gate.
func (g guards) TaskPositionItems() func(http.Handler) http.Handler {
	return markGate(resTaskPositionItems, httpmw.RequireItemTasks(g.iam, iam.ActionTasksWrite, "projectId"))
}

// TaskLinkTarget authorizes tasks:read on the task a new link points at, so a
// member cannot link to (or read the summary of) a task their role hides.
// Declare it after the route's action gate.
func (g guards) TaskLinkTarget() func(http.Handler) http.Handler {
	return markGate(resTaskLinkTarget, httpmw.RequireLinkTarget(g.iam, iam.ActionTasksRead, "projectId"))
}

// TaskBulkChange authorizes tasks:write on every task named in task_ids of a
// bulk update, and the sprint, status, type and assignees the body sets on
// each, before and after, as TaskChange does for one task. Declare it after
// the route's action gate.
func (g guards) TaskBulkChange() func(http.Handler) http.Handler {
	return markGate(resTaskBulkChange, httpmw.RequireBulkTasks(g.iam, iam.ActionTasksWrite, "projectId", g.members, true))
}

// TaskBulkItems authorizes tasks:delete on every task named in task_ids of a
// bulk delete. Declare it after the route's action gate.
func (g guards) TaskBulkItems() func(http.Handler) http.Handler {
	return markGate(resTaskBulkItems, httpmw.RequireBulkTasks(g.iam, iam.ActionTasksDelete, "projectId", nil, false))
}

// ViewCreate authorizes creating a view in the sprint its query names
// (context=sprint&sprint_id=...), or with no sprint for the project-level
// backlog and timeline contexts. Declare it after the route's action gate.
func (g guards) ViewCreate() func(http.Handler) http.Handler {
	return markGate(resViewAttrs, httpmw.RequireRequestAttrsFromRequest(g.iam, iam.ActionViewsWrite,
		httpmw.ProjectChildCollection("projectId", "view"), httpmw.ViewAttrs, true))
}

// ViewReorderItems authorizes views:write on every view named in view_ids of
// a view reorder. Declare it after the route's action gate.
func (g guards) ViewReorderItems() func(http.Handler) http.Handler {
	return markGate(resViewReorderItems, httpmw.RequireViewIDs(g.iam, iam.ActionViewsWrite, "projectId"))
}

// ConfigBundleExport authorizes every agent and automation a configuration
// bundle export names. Declare it after the route's action gate.
func (g guards) ConfigBundleExport() func(http.Handler) http.Handler {
	return markGate(resConfigBundleExport, httpmw.RequireExportSelection(g.iam, "projectId"))
}

// DocCreate authorizes creating a document in the folder its body names.
func (g guards) DocCreate() func(http.Handler) http.Handler {
	return markGate(resDocAttrs, httpmw.RequireRequestAttrs(g.iam, iam.ActionDocsWrite,
		httpmw.ProjectChildCollection("projectId", "doc"), httpmw.DocAttrs, true))
}

// DocView authorizes views:read on the note view a document listing or create
// names in view_id: the notes of a view follow the view's access as well as
// docs:read / docs:write. Declare it after the route's action gate.
func (g guards) DocView() func(http.Handler) http.Handler {
	return markGate(resDocView, httpmw.RequireDocView(g.iam, iam.ActionViewsRead, "projectId"))
}

// FileDocs adds action (docs:read or docs:write) on the project wherever the
// file manager request touches the Documentation subtree, through the nodes the
// targets name. Declare it after the route's files gate.
func (g guards) FileDocs(action iam.Action, targets ...httpmw.FileTarget) func(http.Handler) http.Handler {
	return markGate(resFileDocsArea, httpmw.RequireFileDocsArea(g.iam, g.fileAreas, action, "projectId", targets...))
}

// FileTask adds the action on the task wherever the file manager request touches
// a task's folder, through the nodes the targets name (see RequireFileTask).
// Declare it after the route's files gate.
func (g guards) FileTask(action iam.Action, targets ...httpmw.FileTarget) func(http.Handler) http.Handler {
	return markGate(resFileTask, httpmw.RequireFileTask(g.iam, g.fileTasks, action, "projectId", targets...))
}

// FileIntoTask adds files:read on the project when an update moves the file or
// folder nodeParam names into a task's folder (see RequireFileIntoTask).
// Declare it after the route's files gate.
func (g guards) FileIntoTask(nodeParam string) func(http.Handler) http.Handler {
	return markGate(resFileIntoTask, httpmw.RequireFileIntoTask(g.iam, g.fileTasks, iam.ActionFilesRead, "projectId", nodeParam))
}

// DocTree authorizes op on the documentation folder or document the URL
// parameter names, and on everything in it (see RequireDocTree). Declare it
// after the route's action gate.
func (g guards) DocTree(op httpmw.DocTreeOp, nodeParam string) func(http.Handler) http.Handler {
	return markGate(resDocTree, httpmw.RequireDocTree(g.iam, g.docTrees, op, "projectId", nodeParam))
}

// DocChange authorizes an update of one document: moving it to another folder
// needs the document allowed both where it is and where it goes.
func (g guards) DocChange() func(http.Handler) http.Handler {
	return markGate(resDocAttrs, httpmw.RequireRequestAttrs(g.iam, iam.ActionDocsWrite,
		httpmw.ProjectChildResource("projectId", "doc", "docId"), httpmw.DocAttrs, false))
}

// ConversationByID requires the actions on the conversation the URL names by
// id alone (the agent API and global chat): the conversation is looked up to
// find where it lives, then authorized as project/<P>/conversation/<C> like the
// project routes, or as agent/<A> for a global chat. A missing one is checked on
// agent/*, so a caller who holds the actions there gets the handler's 404.
func (g guards) ConversationByID(idParam string, actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resConversationByID, g.actions(httpmw.ConversationResource(g.conversations, idParam), actions))
}

// GlobalChatSession requires the actions on the agent of the global chat session
// the URL names by id alone. A missing session, or a project's, is checked on
// agent/*, so a caller who holds the actions there gets the handler's 404.
func (g guards) GlobalChatSession(idParam string, actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resGlobalChatSession, g.actions(httpmw.GlobalChatSessionResource(g.chatSessions, idParam), actions))
}

// TaskByNumber is ProjectEntity for the route that addresses a task by its
// project-scoped number: the number is resolved to the task, which the actions
// are then authorized on.
func (g guards) TaskByNumber(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resTask, g.actions(httpmw.TaskByNumberResource(g.taskNumbers, "projectId", "taskNumber"), actions))
}

// TaskByKey authorizes actions on the task named by its global key (e.g.
// "PRJ-1"): the key is resolved to the task, which the actions are then
// authorized on.
func (g guards) TaskByKey(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resTask, g.actions(httpmw.TaskByKeyResource(g.taskNumbers, "taskKey"), actions))
}

// Environment requires the actions on one environment:
// project/{projectId}/environment/{environmentId}. Every route on one
// environment uses it, so Deny statements on the environment and
// environment-scoped roles apply to all of them.
func (g guards) Environment(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resEnvironment, g.actions(httpmw.ProjectChildResource("projectId", "environment", "environmentId"), actions))
}

// AgentUse requires the actions on one project agent:
// project/{projectId}/agent/{agentId} (its chat sessions), so Deny statements
// on the agent and agent-scoped roles apply.
func (g guards) AgentUse(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resAgent, g.actions(httpmw.ProjectChildResource("projectId", "agent", "agentId"), actions))
}

// AgentManage requires the actions to configure one project agent: its
// settings, credentials, MCP servers, skills, env vars, avatar, git setup and
// deletion. Like AgentUse for an agent the project owns, but a global agent
// invited into the project is authorized on "agent/{agentId}" — the resource
// of the /admin/agents routes — so only a workspace-level grant manages it,
// never one scoped to a single project it happens to be invited into
// (GHSA-4g24-wfv6-mqg9).
func (g guards) AgentManage(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resAgent, g.actions(httpmw.ProjectAgentManageResource(g.agentScopes, "projectId", "agentId"), actions))
}

// ChatEnvironment requires environments:read on the environment a new chat
// will run in: the body's environment_id, else the agent's default (nothing
// to check when there is none). Declare it after AgentUse on the same route
// so the environment is only looked up for a caller already allowed to use
// the agent.
func (g guards) ChatEnvironment() func(http.Handler) http.Handler {
	return markGate(resChatEnvironment, httpmw.RequireAction(g.iam, iam.ActionEnvironmentsRead,
		httpmw.ChatEnvironmentResource(g.agentEnvs, "projectId", "agentId")))
}

// SessionEnvironment requires environments:read on the environment of the
// chat session in the URL (nothing to check when it has none). Declare it
// after AgentUse on the same route.
func (g guards) SessionEnvironment() func(http.Handler) http.Handler {
	return markGate(resSessionEnvironment, httpmw.RequireAction(g.iam, iam.ActionEnvironmentsRead,
		httpmw.SessionEnvironmentResource(g.sessionEnv, "projectId", "agentId", "sessionId")))
}

// ConversationAgent refuses the action when the role that allows the project
// conversation the URL names denies it on the conversation's agent, so a Deny
// on an agent also closes its conversations. No Allow on the agent is needed:
// a role may be limited to conversations by conversation.agent_id alone.
// Declare it after the conversation's own gate.
func (g guards) ConversationAgent(action iam.Action) func(http.Handler) http.Handler {
	return markGate(resConversationAgent, httpmw.RequireActions(g.iam, httpmw.ActionCheck{
		Action:   action,
		Resource: httpmw.ProjectConversationResource(g.conversations, "conversationId"),
		Through:  httpmw.ConversationAgentResource(g.conversations, "conversationId"),
	}))
}

// ConversationEnvironment requires environments:read on the environment the
// conversation in the URL runs in. Declare it after ConversationAgent.
func (g guards) ConversationEnvironment() func(http.Handler) http.Handler {
	return markGate(resConversationEnvironment, httpmw.RequireAction(g.iam, iam.ActionEnvironmentsRead,
		httpmw.ConversationEnvironmentResource(g.conversations, "conversationId")))
}

// RetryEnvironment requires environments:read on the environment a retry of
// the conversation in the URL will run in. Declare it after ConversationAgent.
func (g guards) RetryEnvironment() func(http.Handler) http.Handler {
	return markGate(resRetryEnvironment, httpmw.RequireAction(g.iam, iam.ActionEnvironmentsRead,
		httpmw.RetryEnvironmentResource(g.conversations, g.agentEnvs, "conversationId")))
}

func (g guards) actions(res httpmw.ResourceResolver, actions []iam.Action) func(http.Handler) http.Handler {
	return httpmw.RequireActions(g.iam, actionChecks(res, actions)...)
}

// actionChecks checks every action on res.
func actionChecks(res httpmw.ResourceResolver, actions []iam.Action) []httpmw.ActionCheck {
	checks := make([]httpmw.ActionCheck, len(actions))
	for i, a := range actions {
		checks[i] = httpmw.ActionCheck{Action: a, Resource: res}
	}
	return checks
}

// PlatformEntity requires the actions on one platform-level entity:
// "<root>/{idParam}" ("user/{userId}", "role/{roleId}", "agent/{agentId}").
// resource is the template reported to the coverage test.
func (g guards) PlatformEntity(root, idParam, resource string, actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resource, g.actions(httpmw.PlatformChildResource(root, idParam), actions))
}

// PluginInBody requires the actions on the plugin the body's plugin_id names,
// for the plugin route that does not carry the id in its URL.
func (g guards) PluginInBody(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resPluginInBody, g.actions(httpmw.BodyPlugin(), actions))
}

// Initiative requires every action on one initiative
// ("initiative/{initiativeId}").
func (g guards) Initiative(actions ...iam.Action) func(http.Handler) http.Handler {
	return g.PlatformEntity("initiative", "initiativeId", resInitiative, actions...)
}

// ProjectGroup requires every action on one project group
// ("project_group/{groupId}").
func (g guards) ProjectGroup(actions ...iam.Action) func(http.Handler) http.Handler {
	return g.PlatformEntity("project_group", "groupId", resProjectGroup, actions...)
}

// ProjectCreate gates creating a project: projects:create on the group the body
// puts it into, or on the project collection when it names none. The right to
// create on "project" alone does not reach into a group.
func (g guards) ProjectCreate() func(http.Handler) http.Handler {
	return markGate(resProjectCreate, httpmw.RequireAction(g.iam, iam.ActionProjectsCreate, httpmw.BodyProjectGroup("project")))
}

// ProjectMove gates putting a project into a group or taking it out. The caller
// must be able to assign every role inside the project, and a target group also
// needs projects:create on it. Declare it after the route's projects:write gate.
//
// A move hands the project to everybody in the group, now and later. Somebody who
// may only edit the project could otherwise move it into a group they lead and
// give themselves any role in it.
func (g guards) ProjectMove() func(http.Handler) http.Handler {
	everyRole := httpmw.RequireAssignEveryRole(g.iam, "projectId")
	target := httpmw.RequireAction(g.iam, iam.ActionProjectsCreate, httpmw.BodyProjectGroup(""))
	return markGate(resProjectMove, func(next http.Handler) http.Handler {
		return everyRole(target(next))
	})
}

// ProjectRoleCollection requires the actions on every role owned by the
// project: "project/{projectId}/role/*" (list and create).
func (g guards) ProjectRoleCollection(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resProjectRoleCollection, g.actions(httpmw.ProjectChildCollection("projectId", "role"), actions))
}

// ProjectRole requires the actions on one project role:
// "project/{projectId}/role/{roleId}".
func (g guards) ProjectRole(actions ...iam.Action) func(http.Handler) http.Handler {
	return markGate(resProjectRole, g.actions(httpmw.ProjectChildResource("projectId", "role", "roleId"), actions))
}

// GlobalAgentRoles requires every action on one global agent
// ("agent/{agentId}"). Reading an agent's roles needs roles:read and
// agents:read on it; changing them needs agents:write on it plus the
// AssignRoles gate.
func (g guards) GlobalAgentRoles(actions ...iam.Action) func(http.Handler) http.Handler {
	return g.PlatformEntity("agent", "agentId", resGlobalAgent, actions...)
}

// ServiceAccount requires every action on one service account
// ("service_account/{serviceAccountId}").
func (g guards) ServiceAccount(actions ...iam.Action) func(http.Handler) http.Handler {
	return g.PlatformEntity("service_account", "serviceAccountId", resServiceAccount, actions...)
}

// The account gates. A user, an agent and a service account are all accounts,
// so none of these asks which kind it has: idParam is the URL parameter holding
// the account id.

// Control gates whatever would let the caller act as the account: resetting its
// password, minting a key or token for it, changing what it runs or sends data
// to. Every role it holds, in any project or project group, must be one the
// caller holds or may assign (iam.Authorizer.Controls). Declare it after the route's action gate.
func (g guards) Control(idParam string) func(http.Handler) http.Handler {
	return markGate(resControl, httpmw.RequireControl(g.iam, g.groupRoles, idParam))
}

// ControlForEmail is Control for a profile update, only when it sends an email,
// which single sign-on can link accounts by. A rename needs no control.
func (g guards) ControlForEmail(idParam string) func(http.Handler) http.Handler {
	return markGate(resControl, httpmw.RequireControlForEmail(g.iam, g.groupRoles, idParam))
}

// AssignRoles gates replacing an account's platform-wide roles: roles:assign on
// "role/{roleId}" for each role added or removed (see
// httpmw.RequireAssignRoles). Declare it after the route's other gates.
func (g guards) AssignRoles(idParam string) func(http.Handler) http.Handler {
	return markGate(resAssignRoles, httpmw.RequireAssignRoles(g.iam, httpmw.AccountRolesTarget(g.roles, idParam)))
}

// GrantDefaultRole gates creating a user or a global agent. Both start with the
// default role, and the creator chooses what controls them (the password; the
// prompt and model endpoint), so the caller must hold that role or may assign
// it. Declare it after the route's action gate.
func (g guards) GrantDefaultRole() func(http.Handler) http.Handler {
	return markGate(resDefaultRole, httpmw.RequireDefaultRole(g.iam, g.roles))
}

// AssignMemberRoles is the assignment gate of PUT /projects/{projectId}/members/{memberId}/roles:
// roles:assign on "project/{projectId}/role/{roleId}" for each role added to or
// removed from the member, whoever owns the role.
func (g guards) AssignMemberRoles() func(http.Handler) http.Handler {
	return markGate(resAssignProjectRoles, httpmw.RequireAssignRoles(g.iam, httpmw.MemberRolesTarget(g.roles, "projectId", "memberId")))
}

// AssignGroupMemberRoles is the assignment gate of
// PUT /project-groups/{groupId}/members/{accountId}: roles:assign on
// "project_group/{groupId}/role/{roleId}" for each role added or removed. Roles
// held inside a project of the group give no right here. Declare it after
// ProjectGroup.
func (g guards) AssignGroupMemberRoles() func(http.Handler) http.Handler {
	return markGate(resAssignGroupRoles, httpmw.RequireAssignRoles(g.iam, httpmw.GroupMemberRolesTarget(g.groupRoles, "groupId", "accountId")))
}

// AssignNewProjectPrincipalRoles is the assignment gate of the routes that
// create a project member or agent with role_ids (POST /members, POST /agents):
// roles:assign on "project/{projectId}/role/{roleId}" for each role in
// role_ids. A request without role_ids assigns nothing and needs nothing.
func (g guards) AssignNewProjectPrincipalRoles() func(http.Handler) http.Handler {
	return markGate(resAssignProjectRoles, httpmw.RequireAssignRoles(g.iam, httpmw.NewProjectPrincipalTarget("projectId")))
}

// SimulateWithPrincipal admits any authenticated caller to a what-if
// simulation of a policy alone, but requires roles:read on the role
// collection ("role/*") when the request names a principal (that exposes the
// principal's grants). It is deliberately not a marked gate: the route is open
// to authenticated callers and the coverage test lists it as such.
func (g guards) SimulateWithPrincipal() func(http.Handler) http.Handler {
	return httpmw.RequireActionsForSimulatedPrincipal(g.iam,
		httpmw.ActionCheck{Action: iam.ActionRolesRead, Resource: httpmw.StaticResource(iam.PlatformResource(iam.ActionRolesRead))})
}
