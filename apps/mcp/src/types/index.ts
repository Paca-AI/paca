export interface PacaConfig {
	apiKey: string;
	baseURL: string;
	/**
	 * Base URL used to resolve plugin MCP entry URLs (e.g. relative paths like
	 * `/plugins-mcp/<id>/mcp.js`).  Defaults to `baseURL` when not set.
	 *
	 * In Docker deployments the MCP bundles are served by the gateway (Caddy),
	 * not by the API service, so this should be set to the gateway's internal
	 * URL (e.g. `http://gateway`).
	 */
	gatewayURL?: string;
	/**
	 * Set when this server answers a remote (HTTP) client rather than a local
	 * stdio one. Tools in LOCAL_ONLY_TOOL_NAMES (tools/remote-safety.ts) act
	 * on the server's own machine, so they are hidden and refused.
	 */
	remote?: boolean;
	/**
	 * The agent this MCP server runs for (selects agent mode). It is not sent
	 * to the API: the agent is identified by the API key (apiKey), which is
	 * the agent's own.
	 */
	agentId?: string;
	/**
	 * Project UUID — required when agentId is provided AND the agent is
	 * project-scoped ("single-project agent mode": every tool call is
	 * pinned to this one project, see server.ts). Left unset for a
	 * global-scope agent (agentId set, no fixed project) or a personal API
	 * key — either runs "unpinned": each tool call may target any project
	 * the caller has permission in, passed explicitly per call.
	 */
	projectId?: string;
	/**
	 * UUID of the conversation this MCP server instance is running as part
	 * of — set unconditionally by agent-runner's buildMCPServers
	 * (PACA_CONVERSATION_ID), unlike projectId. Unset only for a personal API
	 * key running outside any conversation.
	 */
	conversationId?: string;
	/**
	 * Names (e.g. "com.paca.github") of the Git provider plugins installed,
	 * forwarded from the agent-runner trigger's repo_plugin_ids field as
	 * PACA_REPO_PLUGIN_IDS (comma-separated). Only used to decide whether the
	 * Git tools are offered; the tools themselves talk to core. Empty or unset
	 * means no Git provider is installed, in which case the
	 * repo tools (list_repositories/clone_repository/push_branch) are hidden
	 * entirely — see server.ts's tool-listing handler.
	 */
	repoPluginIds?: string[];
	/**
	 * Answer a redirect with an error instead of following it. fetch sends
	 * X-API-Key to wherever a redirect points and repeats a redirected POST as
	 * a GET. The command line sets this; the MCP server does not, because
	 * setups with an http:// address that redirects to https:// work today.
	 */
	refuseRedirects?: boolean;
	/** Give up on a request after this long. Unset: no limit of our own. */
	timeoutMs?: number;
}

export interface SuccessEnvelope<T> {
	success: true;
	data: T;
	request_id?: string;
}

export interface ApiErrorEnvelope {
	success: false;
	error_code: string;
	error: string;
	request_id?: string;
}

export type ApiEnvelope<T> = SuccessEnvelope<T> | ApiErrorEnvelope;

/** The person an API key belongs to. */
export interface CurrentUser {
	id: string;
	username: string;
	full_name: string;
}

// ==================== Project ====================

export interface Project {
	id: string;
	name: string;
	description: string;
	task_id_prefix: string;
	settings: Record<string, unknown>;
	created_by?: string;
	created_at: string;
	project_group_id?: string | null;
}

export interface ProjectListResult {
	items: Project[];
	total: number;
	page: number;
	page_size: number;
}

export interface CreateProjectInput {
	name: string;
	description?: string;
	task_id_prefix?: string;
	project_group_id?: string;
}

export interface UpdateProjectInput {
	name?: string;
	description?: string;
	task_id_prefix?: string;
}

export interface ProjectGroup {
	id: string;
	name: string;
	project_count: number;
	actions: string[];
}

// ==================== Initiative ====================

export const INITIATIVE_STATUSES = [
	"proposed",
	"active",
	"paused",
	"completed",
	"canceled",
] as const;

export interface Initiative {
	id: string;
	title: string;
	description?: unknown[] | null;
	status: (typeof INITIATIVE_STATUSES)[number];
	importance: number;
	owner_id: string | null;
	owner: { id: string; name: string } | null;
	start_date: string | null;
	target_date: string | null;
	metric: {
		name: string | null;
		unit: string | null;
		baseline: number | null;
		target: number | null;
		current: number | null;
		updated_at: string | null;
		progress: number | null;
	};
	work: {
		done: number;
		total: number;
		partial: boolean;
		projects: {
			project_id: string;
			name: string;
			task_id_prefix: string;
			done: number;
			total: number;
		}[];
	};
}

export interface InitiativeTask extends Task {
	key: string;
	progress: { done: number; total: number };
}

// ==================== Task ====================

export interface Task {
	id: string;
	project_id: string;
	title: string;
	task_number: number;
	task_type_id?: string | null;
	status_id?: string | null;
	sprint_id?: string | null;
	parent_task_id?: string | null;
	description?: unknown[] | null;
	importance: number;
	story_points?: number | null;
	assignee_ids?: string[];
	reporter_id?: string | null;
	custom_fields: Record<string, unknown>;
	start_date?: string | null;
	due_date?: string | null;
	tags?: string[];
	view_position?: number | null;
	view_group_key?: string | null;
	created_at: string;
	updated_at: string;
	/** Row version, raised by every update; the If-Match value for writes. */
	version?: number;
	/** The people behind assignee_ids and reporter_id; only in lists that ask
	 *  for them. */
	assignees?: ProjectMember[];
	reporter?: ProjectMember;
}

/** What a task list can be narrowed to. Filters combine with AND. */
export interface TaskFilters {
	/** null: tasks in no sprint. */
	sprintId?: string | null;
	statusId?: string;
	statusIds?: string[];
	/** Tasks that have no status; cannot be combined with the status filters. */
	withoutStatus?: boolean;
	/** null: tasks assigned to nobody. */
	assigneeId?: string | null;
	assigneeIds?: string[];
	reporterIds?: string[];
	taskTypeIds?: string[];
	parentTaskId?: string;
	/** Tasks with any of these tags. */
	tags?: string[];
	dueDateBefore?: string;
	dueDateAfter?: string;
	startDateBefore?: string;
	startDateAfter?: string;
	storyPointsMin?: number;
	storyPointsMax?: number;
	/** Text in the title, or "#" and the task's number. */
	search?: string;
	searchContent?: boolean;
}

export interface TaskListResult {
	items: Task[];
	total: number;
	page: number;
	page_size: number;
}

export interface CreateTaskInput {
	project_id: string;
	title: string;
	description?: string;
	status_id?: string | null;
	task_type_id?: string | null;
	sprint_id?: string | null;
	assignee_id?: string | null;
	/** Project member IDs; replaces the whole set and wins over assignee_id. */
	assignee_ids?: string[];
	parent_task_id?: string | null;
	importance?: number;
	story_points?: number | null;
	tags?: string[];
	start_date?: string | null;
	due_date?: string | null;
	custom_fields?: Record<string, unknown>;
}

export interface UpdateTaskInput {
	title?: string;
	description?: string;
	status_id?: string | null;
	task_type_id?: string | null;
	sprint_id?: string | null;
	assignee_id?: string | null;
	/** Project member IDs; replaces the whole set and wins over assignee_id. */
	assignee_ids?: string[];
	reporter_id?: string | null;
	parent_task_id?: string | null;
	importance?: number;
	story_points?: number | null;
	tags?: string[];
	start_date?: string | null;
	due_date?: string | null;
	custom_fields?: Record<string, unknown>;
}

// ==================== Sprint ====================

export type SprintStatus = "planned" | "active" | "completed";

export interface Sprint {
	id: string;
	project_id: string;
	name: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status: SprintStatus;
	created_at: string;
	updated_at: string;
}

export interface SprintListResult {
	items: Sprint[];
}

export interface CreateSprintInput {
	project_id: string;
	name: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status?: SprintStatus;
}

export interface UpdateSprintInput {
	name?: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status?: SprintStatus;
}

export interface CompleteSprintInput {
	move_to_sprint_id?: string | null;
}

// ==================== Document ====================

export interface Document {
	id: string;
	project_id?: string | null;
	folder_id?: string | null;
	/** The note view a note belongs to; absent on documents of the docs tree. */
	view_id?: string | null;
	title: string;
	content: unknown[] | null;
	position: number;
	created_by?: string | null;
	updated_by?: string | null;
	created_at: string;
	updated_at: string;
	/** Hash of the content alone; the If-Match value for writes. */
	content_hash?: string;
	/** The repository file a managed copy is pushed from. */
	source?: DocSource | null;
	/** A locked managed copy changes only through a push from its repository. */
	source_locked?: boolean;
	/** Account that locked the document; unlocking or editing it needs that account or `docs:lock`. */
	locked_by?: string;
}

/** The repository file a managed document copy comes from. */
export interface DocSource {
	repository: string;
	path: string;
	commit?: string;
}

export interface DocumentSearchHit {
	id: string;
	project_id?: string | null;
	folder_id?: string | null;
	title: string;
	matched_in: "title" | "content";
	snippet?: string;
	/** 1-based block of the first content match (absent for title matches). */
	block?: number;
	updated_at: string;
}

export interface DocumentListResult {
	items: Document[];
}

export interface CreateDocumentInput {
	project_id: string;
	title: string;
	folder_id?: string | null;
	/** Creates a note of this note view instead of a docs-tree document. */
	view_id?: string;
	content?: string;
	position?: number;
	/** Why the write was made, what made it and its task (see write_doc). */
	note?: string;
	client?: string;
	task?: string;
}

export interface UpdateDocumentInput {
	title?: string;
	content?: string;
	folder_id?: string | null;
	position?: number;
}

// ==================== Document Folders ====================

export interface DocumentFolder {
	id: string;
	project_id?: string | null;
	parent_id?: string | null;
	name: string;
	position: number;
	created_by?: string | null;
	created_at: string;
	updated_at: string;
}

export interface DocumentFolderListResult {
	items: DocumentFolder[];
}

export interface CreateFolderInput {
	name: string;
	parent_id?: string;
	position?: number;
}

export interface UpdateFolderInput {
	name?: string;
	parent_id?: string | null;
	position?: number;
}

// ==================== Document Snapshots ====================

export interface DocumentSnapshot {
	id: string;
	document_id?: string | null;
	title: string;
	content: unknown[] | null;
	snapshot_number: number;
	/** Absent on snapshots taken before hashes were stored. */
	content_hash?: string;
	created_by?: string | null;
	created_by_name?: string;
	created_at: string;
}

export interface DocumentSnapshotListResult {
	items: DocumentSnapshot[];
}

// ==================== Document Activities ====================

export type DocActivityType =
	| "doc.created"
	| "doc.updated"
	| "doc.deleted"
	| "doc.moved"
	| "doc.folder.created"
	| "doc.folder.updated"
	| "doc.folder.deleted"
	| "comment";

export interface FieldChange {
	field: string;
	old: string;
	new: string;
}

export interface DocActivityContent {
	text?: unknown;
	changes?: FieldChange[] | null;
	[key: string]: unknown;
}

export interface DocumentActivity {
	id: string;
	document_id: string;
	actor_id: string | null;
	actor_name: string;
	actor_username: string;
	activity_type: DocActivityType;
	content: string | DocActivityContent | null;
	created_at: string;
	updated_at: string;
}

export interface DocumentActivityListResult {
	items: DocumentActivity[];
}

// ==================== Document Comments ====================
// The API's add/update comment endpoints both respond with the same
// DocActivityResponse DTO as list-activities (actor_id/actor_name/
// actor_username, not a separate user_id/user_name shape), so comment
// methods are typed as DocumentActivity rather than a distinct interface.

// ==================== Project Members ====================

export interface MemberRoleSummary {
	id: string;
	name: string;
}

export interface ProjectMember {
	id: string;
	project_id: string;
	user_id: string;
	roles: MemberRoleSummary[];
	username: string;
	full_name: string;
	member_type?: "human" | "agent" | "service_account";
	joined_at?: string;
}

export interface AddMemberInput {
	user_id: string;
	role_ids: string[];
}

export interface ReplaceMemberRolesInput {
	role_ids: string[];
}

// ==================== Project Roles ====================

/** One statement of an IAM policy document. */
export interface PolicyStatement {
	sid?: string;
	effect: "Allow" | "Deny";
	actions: string[];
	resources: string[];
	conditions?: Record<string, Record<string, unknown>>;
}

/** An IAM policy document: the only shape the roles API accepts. */
export interface RolePolicy {
	version?: string;
	statements: PolicyStatement[];
}

export interface ProjectRole {
	id: string;
	project_id?: string | null;
	name: string;
	description?: string | null;
	policy: RolePolicy;
	is_system?: boolean;
	is_default?: boolean;
	attachment_count?: number;
	created_at: string;
	updated_at: string;
}

export interface CreateRoleInput {
	name: string;
	description?: string;
	policy: RolePolicy;
}

export interface UpdateRoleInput {
	name: string;
	description: string;
	policy: RolePolicy;
}

// ==================== Task Types ====================

export interface TaskType {
	id: string;
	project_id: string;
	name: string;
	icon?: string | null;
	color?: string | null;
	description?: string | null;
	is_default?: boolean;
	is_system?: boolean;
	created_at: string;
	updated_at: string;
}

export interface CreateTaskTypeInput {
	name: string;
	icon?: string;
	color?: string;
	description?: string;
}

export interface UpdateTaskTypeInput {
	name?: string;
	icon?: string | null;
	color?: string | null;
	description?: string | null;
}

// ==================== Task Statuses ====================

export type StatusCategory =
	| "backlog"
	| "refinement"
	| "ready"
	| "todo"
	| "inprogress"
	| "done";

export interface TaskStatus {
	id: string;
	project_id: string;
	name: string;
	color?: string | null;
	position: number;
	category: StatusCategory;
	is_default?: boolean;
	created_at: string;
	updated_at: string;
}

export interface CreateTaskStatusInput {
	name: string;
	color?: string;
	category: StatusCategory;
	position: number;
}

export interface UpdateTaskStatusInput {
	name?: string;
	color?: string;
	category?: StatusCategory;
	position?: number;
}

// ==================== Views ====================

export type ViewType =
	| "table"
	| "board"
	| "gantt"
	| "calendar"
	| "plugin"
	| "note";
export type ViewLayout = "Board" | "Table" | "Gantt";
export type ViewsContext = "sprint" | "backlog" | "timeline";

export type FilterEntry = boolean | FilterConfig;

export interface FilterConfig {
	all: boolean;
	items?: Record<string, FilterEntry>;
}

export interface CustomFieldFilterConfig {
	selector?: FilterConfig;
	min?: number;
	max?: number;
	after?: string;
	before?: string;
	contains?: string;
}

export interface ViewFilters {
	task_types?: FilterConfig;
	statuses?: FilterConfig;
	assignees?: FilterConfig;
	reporters?: FilterConfig;
	sprints?: FilterConfig;
	custom_fields?: Record<string, CustomFieldFilterConfig>;
}

export interface ViewConfig {
	fields?: string[];
	column_by?: string;
	swimlanes?: string;
	sort_by?: string;
	field_sum?: string;
	slice_by?: string;
	filters?: ViewFilters;
	/** Required when view_type is "plugin": the reverse-DNS plugin manifest ID that provides this view (e.g. "com.paca.dashboard"). On update_view, null explicitly clears an existing binding. */
	plugin_manifest_id?: string | null;
	/** Required when view_type is "plugin": the component name from that plugin's "view" extension point (e.g. "DashboardIntegrationView"). On update_view, null explicitly clears an existing binding. */
	plugin_component?: string | null;
}

export interface View {
	id: string;
	project_id: string;
	name: string;
	view_type: ViewType;
	layout?: ViewLayout;
	config?: ViewConfig;
	context?: string;
	sprint_id?: string | null;
	position: number;
	created_at: string;
	updated_at: string;
}

export interface CreateViewInput {
	name: string;
	view_type: ViewType;
	context?: string;
	sprint_id?: string | null;
	config?: ViewConfig;
}

export interface UpdateViewInput {
	name?: string;
	view_type?: ViewType;
	context?: string;
	sprint_id?: string | null;
	config?: ViewConfig;
	position?: number;
}

export interface TaskPosition {
	task_id: string;
	view_id: string;
	position: number;
	group_key?: string | null;
}

export interface ReorderViewsInput {
	view_ids: string[];
}

export interface MoveTaskPositionInput {
	position: number;
	group_key?: string | null;
}

export interface BulkMoveTasksInput {
	items: Array<{
		task_id: string;
		position: number;
		group_key?: string | null;
	}>;
}

// ==================== Custom Fields ====================

export type FieldType =
	| "text"
	| "number"
	| "date"
	| "select"
	| "multi_select"
	| "boolean"
	| "url"
	| "long_text";

export interface CustomFieldOption {
	value: string;
	color?: string | null;
}

export interface CustomFieldDefinition {
	id: string;
	project_id: string;
	field_key: string;
	display_name: string;
	field_type: FieldType;
	options: CustomFieldOption[];
	is_required: boolean;
	use_in_search: boolean;
	rows: number;
	created_at: string;
	updated_at: string;
}

export interface CreateCustomFieldInput {
	display_name: string;
	field_key: string;
	field_type: FieldType;
	options?: CustomFieldOption[];
	is_required?: boolean;
	use_in_search?: boolean;
	rows?: number;
}

export interface UpdateCustomFieldInput {
	display_name?: string;
	field_type?: FieldType;
	options?: CustomFieldOption[];
	is_required?: boolean;
	use_in_search?: boolean;
	rows?: number;
}

// ==================== Project Files ====================

export interface ProjectFileNode {
	id: string;
	project_id: string | null;
	parent_id: string | null;
	kind: "file" | "folder" | "doc";
	name: string;
	source?: string;
	content_type?: string;
	size: number;
	owner_id: string | null;
	owner_name?: string;
	created_at: string;
	updated_at: string;
	deleted_at?: string;
	accessed_at?: string;
	starred: boolean;
	system?: string;
	area?: string;
	locked: boolean;
}

export interface ProjectFileDownload {
	url: string;
	name: string;
	content_type: string;
	size: number;
	expires_at: string;
}

// ==================== Attachments ====================

export interface AttachmentFile {
	id: string;
	file_name: string;
	content_type: string;
	file_size: number;
	created_at: string;
}

/** A file that belongs to a document (an image in it, say). */
export type DocFile = AttachmentFile;

export interface Attachment {
	id: string;
	task_id: string;
	file_id: string;
	created_by?: string | null;
	created_at: string;
	file: AttachmentFile;
}

export interface UploadSession {
	file_id: string;
	is_multipart: boolean;
	upload_url?: string;
	multipart?: {
		upload_id: string;
		parts: Array<{
			part_number: number;
			upload_url: string;
		}>;
	};
}

// ==================== Project Activity Log ====================

export interface ProjectActivity {
	id: string;
	entity_type: string;
	entity_id?: string | null;
	/** Current title; may be empty once the entity is gone. */
	entity_title: string;
	entity_deleted: boolean;
	/** Project member ID; absent for system entries. */
	actor_id?: string | null;
	actor_name: string;
	actor_username: string;
	origin: string;
	/** The event topic, e.g. "task.updated", or "comment". */
	activity_type: string;
	/** Shape depends on activity_type. */
	content: Record<string, unknown> | unknown[] | null;
	created_at: string;
}

export interface ProjectActivityFilters {
	entityTypes?: string[];
	/** Project member IDs. */
	actorIds?: string[];
	origins?: string[];
	activityTypes?: string[];
	createdAfter?: string;
	createdBefore?: string;
	search?: string;
}

// ==================== Task Activities & Comments ====================

export interface TaskActivity {
	id: string;
	task_id: string;
	actor_id?: string | null;
	actor_name: string;
	actor_username: string;
	activity_type: string;
	content: Record<string, unknown>;
	created_at: string;
	updated_at: string;
}

export interface TaskActivityListResult {
	items: TaskActivity[];
}

export interface TaskComment {
	id: string;
	task_id: string;
	user_id: string;
	user_name: string;
	content: string;
	created_at: string;
	updated_at: string;
}

export interface CreateCommentInput {
	content: string;
}

export interface UpdateCommentInput {
	content: string;
}

// ==================== GitHub Integration ====================

export interface GitHubIntegration {
	id: string;
	project_id: string;
	created_at: string;
	updated_at: string;
}

export interface AccessibleRepo {
	full_name: string;
	owner: string;
	repo_name: string;
	default_branch: string;
	private: boolean;
	description: string;
}

export interface GitHubRepository {
	id: string;
	project_id: string;
	integration_id: string;
	owner: string;
	repo_name: string;
	full_name: string;
	default_branch: string;
	webhook_id: number;
	created_at: string;
	updated_at: string;
}

export interface PullRequest {
	id: string;
	project_id: string;
	repo_id: string;
	pr_number: number;
	github_pr_id: number;
	title: string;
	state: "open" | "closed" | "merged";
	html_url: string;
	head_branch: string;
	base_branch: string;
	author: string;
	merged_at: string | null;
	created_at: string;
	updated_at: string;
}

export interface TaskBranch {
	id: string;
	task_id: string;
	repo_id: string;
	branch_name: string;
	created_at: string;
}

export interface SetTokenInput {
	token: string;
}

export interface LinkRepositoryInput {
	owner: string;
	repo_name: string;
}

export interface LinkPRInput {
	repo_id: string;
	pr_number: number;
}

export interface CreateBranchInput {
	repo_id: string;
	branch_name: string;
	source_branch?: string;
}

export interface CreateBranchResult {
	branch_name: string;
}

// ==================== Task Links ====================

export type LinkType = "blocks" | "relates_to" | "duplicates";
export type DisplayLinkType =
	| "blocks"
	| "relates_to"
	| "duplicates"
	| "is_blocked_by"
	| "is_duplicated_by";

export interface LinkedTaskSummary {
	id: string;
	task_number: number;
	title: string;
	status_id?: string | null;
	task_type_id?: string | null;
	importance: number;
	/** The caller may not read this task: only `id` is meaningful */
	restricted?: boolean;
	assignee_ids: string[];
}

export interface TaskLink {
	id: string;
	source_task_id: string;
	target_task_id: string;
	link_type: LinkType;
	display_link_type: DisplayLinkType;
	linked_task: LinkedTaskSummary;
	created_by?: string | null;
	created_at: string;
}

export interface CreateTaskLinkInput {
	target_task_id: string;
	link_type: LinkType;
}

// ==================== Automation ====================
// A project-scoped graph of Trigger/Condition/Action nodes connected by
// edges — replaces the old task-dependency workflow canvas and the flat
// trigger/condition/action rule list with one unified model.

export const AUTOMATION_STATUSES = ["active", "inactive"] as const;
export type AutomationStatus = (typeof AUTOMATION_STATUSES)[number];
export type AutomationNodeKind = "trigger" | "condition" | "action";

export interface Automation {
	id: string;
	project_id: string;
	name: string;
	description: string;
	status: AutomationStatus;
	created_by?: string | null;
	created_at: string;
	updated_at: string;
}

export interface AutomationNode {
	id: string;
	automation_id: string;
	kind: AutomationNodeKind;
	type: string;
	config: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface AutomationEdge {
	id: string;
	automation_id: string;
	source_node_id: string;
	source_handle?: string | null;
	target_node_id: string;
}

export interface AutomationGraph {
	automation: Automation;
	nodes: AutomationNode[];
	edges: AutomationEdge[];
}

export type AutomationRunStatus = "running" | "completed" | "failed";
export type AutomationRunStepStatus = "completed" | "failed" | "skipped";

export interface AutomationRun {
	id: string;
	automation_id: string;
	trigger_node_id: string;
	task_id: string;
	status: AutomationRunStatus;
	started_at: string;
	finished_at?: string | null;
}

export interface AutomationRunStep {
	id: string;
	run_id: string;
	node_id: string;
	status: AutomationRunStepStatus;
	input_snapshot?: Record<string, unknown> | null;
	output_snapshot?: Record<string, unknown> | null;
	error?: string;
	executed_at: string;
}

export interface CreateAutomationInput {
	name: string;
	description?: string;
}

export interface UpdateAutomationInput {
	name?: string;
	description?: string;
}

export interface AddAutomationNodeInput {
	kind: AutomationNodeKind;
	type: string;
	config?: Record<string, unknown>;
	pos_x?: number;
	pos_y?: number;
}

export interface UpdateAutomationNodeInput {
	config?: Record<string, unknown>;
	pos_x?: number;
	pos_y?: number;
}

export interface AddAutomationEdgeInput {
	source_node_id: string;
	source_handle?: string | null;
	target_node_id: string;
}

// ==================== Agent Conversations (conversation-tools) ====================
// Read-only view used by the read_conversation tool to let one agent read
// another conversation's transcript (e.g. one attached as chat context).
// Field-for-field mirror of services/api's dto.AgentConversationResponse /
// dto.AgentConversationEventResponse. ProjectID/TriggeredByMemberID are unset
// for a global-chat conversation, which carries ActorAccountID instead — see
// that DTO's doc comment.

export type ConversationStatus =
	| "queued"
	| "running"
	| "paused"
	| "finished"
	| "failed"
	| "stopped";

export type ConversationTriggerType =
	| "task_assigned"
	| "comment_mention"
	| "chat_message"
	| "description_write"
	| "automation_message";

export interface AgentConversation {
	id: string;
	agent_id: string;
	project_id?: string | null;
	trigger_type: ConversationTriggerType;
	task_id?: string | null;
	chat_session_id?: string | null;
	triggered_by_member_id?: string | null;
	actor_account_id?: string | null;
	status: ConversationStatus;
	iteration_count: number;
	input_tokens: number;
	output_tokens: number;
	total_tokens: number;
	cost_usd?: number | null;
	error_message?: string | null;
	pr_url?: string | null;
	started_at?: string | null;
	finished_at?: string | null;
	created_at: string;
	agent_name?: string;
	agent_handle?: string;
	environment_id?: string | null;
}

export interface AgentConversationEvent {
	id: string;
	conversation_id: string;
	event_index: number;
	event_type: string;
	event_source: "agent" | "user" | "system";
	payload: Record<string, unknown>;
	created_at: string;
}

/**
 * Query params for one page of a conversation's events — see
 * conversation_handler.go's parseConversationEventWindowQuery. `after` and
 * `before` are mutually exclusive; leaving both unset opens on the newest
 * `limit` events.
 */
export interface ConversationEventWindow {
	after?: string;
	before?: string;
	limit?: number;
}

export interface ConversationEventPage {
	items: AgentConversationEvent[];
	total: number;
	/** Opaque cursor to resume forward toward newer events (pass as `after`), or null. */
	next_cursor: string | null;
	/** Opaque cursor to resume backward toward older events (pass as `before`), or null when this page already starts at event_index 0. */
	prev_cursor: string | null;
}

// ==================== Repository (repo-tools) ====================

/**
 * A repository linked to a project, from core's
 * `GET /api/v1/projects/{projectId}/git/repositories`. `clone_url` never
 * carries credentials.
 */
export interface GitRepository {
	id: string;
	provider_id: string;
	host: string;
	full_path: string;
	default_branch: string;
	clone_url: string;
	/** What the repository is for, written by project members; may be empty. */
	description?: string;
}

/**
 * A short-lived credential for ONE git operation, from core's
 * `POST .../git/repositories/{repoId}/credential/{read|write}`. `secret` must
 * never be logged or shown to a model.
 */
export interface GitCredential {
	username: string;
	secret: string;
	expires_at: string | null;
}

/**
 * A comment pinned to one element of one page, created via the Paca browser
 * extension while viewing a forwarded port of a running environment. Mirrors
 * services/api's PageAnnotationResponse — see
 * services/api/internal/transport/http/dto/annotation_dto.go.
 */
export interface AnnotationElementSnapshot {
	tag_name: string;
	text_excerpt: string;
	outer_html_excerpt: string;
	accessible_name: string;
	role: string;
}

export interface AnnotationConsoleEntry {
	level: string;
	message: string;
	timestamp: string;
}

export interface AnnotationFailedRequest {
	method: string;
	url: string;
	status_code: number;
	error?: string;
}

export interface AnnotationComment {
	id: string;
	body: string;
	created_by: string;
	created_by_name: string;
	created_by_username: string;
	created_at: string;
	updated_at: string;
}

export interface PageAnnotation {
	id: string;
	project_id: string;
	environment_id: string;
	port_forward_id: string;
	page_path: string;
	element_selector: string;
	element_snapshot: AnnotationElementSnapshot;
	console_errors: AnnotationConsoleEntry[];
	failed_requests: AnnotationFailedRequest[];
	screenshot_file_id: string | null;
	body: string;
	status: "open" | "resolved";
	task_id: string | null;
	created_by: string;
	created_by_name: string;
	created_by_username: string;
	created_at: string;
	updated_at: string;
	comments: AnnotationComment[];
}

export interface AnnotationListResult {
	items: PageAnnotation[];
	next_cursor?: string | null;
}

// ==================== API Response Helpers ====================

export interface APIResponse<T> {
	items?: T[];
	[key: string]: any;
}
