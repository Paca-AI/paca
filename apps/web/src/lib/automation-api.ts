import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import type { Translations } from "./plugin-api";

// ── API shapes ────────────────────────────────────────────────────────────────

export type AutomationStatus = "active" | "inactive";
export type NodeKind = "trigger" | "condition" | "action";

export const TRIGGER_TYPES = [
	"status_changed",
	"task_created",
	"assignee_changed",
	"priority_changed",
	"tag_added",
	"field_changed",
	"comment_added",
	"link_added",
	"attachment_added",
	"child_changed",
	"due_date_reached",
	"predecessor_done",
	"cron",
	"api_trigger",
	"sprint_created",
	"sprint_started",
	"sprint_completed",
	"sprint_deleted",
] as const;
export type TriggerType = (typeof TRIGGER_TYPES)[number];

// Groups TRIGGER_TYPES by the activity stream each fires from, so the "Add
// Trigger" picker can section a flat 13-item list instead of dumping it all
// in one scroll — see AutomationNodePalette.
export const TRIGGER_TYPE_GROUPS = [
	{
		labelKey: "taskEvents",
		types: [
			"status_changed",
			"task_created",
			"assignee_changed",
			"priority_changed",
			"tag_added",
			"field_changed",
			"due_date_reached",
		],
	},
	{
		labelKey: "taskActivity",
		types: [
			"child_changed",
			"comment_added",
			"link_added",
			"attachment_added",
			"predecessor_done",
		],
	},
	{
		labelKey: "sprintEvents",
		types: [
			"sprint_created",
			"sprint_started",
			"sprint_completed",
			"sprint_deleted",
		],
	},
	{
		labelKey: "scheduleWebhook",
		types: ["cron", "api_trigger"],
	},
] as const satisfies readonly {
	labelKey: string;
	types: readonly TriggerType[];
}[];

export const ACTION_TYPES = [
	"update_task",
	"create_task",
	"link_task",
	"add_comment",
	"notify",
	"trigger_ai_agent",
	"call_api",
	"wait",
	"update_sprint",
	"complete_sprint",
] as const;
export type ActionType = (typeof ACTION_TYPES)[number];

// Groups ACTION_TYPES for the "Add Action" picker, like TRIGGER_TYPE_GROUPS.
export const ACTION_TYPE_GROUPS = [
	{
		labelKey: "taskActions",
		types: ["update_task", "create_task", "link_task", "add_comment", "notify"],
	},
	{
		labelKey: "flowActions",
		types: ["trigger_ai_agent", "call_api", "wait"],
	},
	{
		labelKey: "sprintActions",
		types: ["update_sprint", "complete_sprint"],
	},
] as const satisfies readonly {
	labelKey: string;
	types: readonly ActionType[];
}[];

export const CONDITION_NODE_TYPE = "condition";

export interface Automation {
	id: string;
	project_id: string;
	name: string;
	description: string;
	status: AutomationStatus;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

export interface AutomationListResult {
	items: Automation[];
	next_cursor?: string | null;
}

export interface AutomationNode {
	id: string;
	automation_id: string;
	kind: NodeKind;
	type: string;
	config: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface AutomationEdge {
	id: string;
	automation_id: string;
	source_node_id: string;
	source_handle: string | null;
	target_node_id: string;
}

export interface AutomationGraph {
	automation: Automation;
	nodes: AutomationNode[];
	edges: AutomationEdge[];
}

export type RunStatus = "running" | "completed" | "failed";
export type RunStepStatus = "completed" | "failed" | "skipped";

export interface AutomationRun {
	id: string;
	automation_id: string;
	trigger_node_id: string;
	/** Null when the trigger that started this run had no target task
	 * configured (only possible when the whole walk stayed within call_api
	 * actions). */
	task_id: string | null;
	status: RunStatus;
	started_at: string;
	finished_at: string | null;
}

export interface AutomationRunStep {
	id: string;
	run_id: string;
	node_id: string;
	status: RunStepStatus;
	input_snapshot: Record<string, unknown> | null;
	output_snapshot: Record<string, unknown> | null;
	error?: string;
	executed_at: string;
}

export interface DependencyMapEntry {
	automation_id: string;
	automation_name: string;
	node_id: string;
	target_task_id: string;
	watched_task_ids: string[];
}

// A single field within a plugin node's configSchema (JSON Schema, draft-07
// subset). Only the shape the config-panel's SchemaConfigForm knows how to
// render is modeled here — plugins are expected to stick to this subset for
// their automation node configSchema (see paca-plugin-github/time-logging's
// plugin.json for real examples).
export interface PluginNodeConfigSchemaProperty {
	type?: "string" | "integer" | "number" | "boolean";
	title?: string;
	/** Rendered as a Select dropdown when present. */
	enum?: string[];
	/** "textarea" -> multi-line Textarea, "date" -> <input type="date">,
	 * "member" -> a project-member picker Select (options come from the
	 * config panel's own members list, not this schema — the plugin just
	 * asks for a member ID instead of asking the user to type one in). */
	format?: string;
	minimum?: number;
	default?: string | number | boolean;
}

// A plugin node's config shape, declared under plugin.json's
// automation.{triggers,conditions,actions}[].configSchema. Drives
// SchemaConfigForm's UI-field rendering in automation-node-config-panel.tsx
// instead of the raw-JSON fallback.
export interface PluginNodeConfigSchema {
	type?: string;
	required?: string[];
	properties?: Record<string, PluginNodeConfigSchemaProperty>;
}

// A plugin-contributed node type — Type is reverse-DNS namespaced (e.g.
// "com.acme.github.pr_merged") and doubles as its own registry key.
export interface PluginNodeType {
	type: string;
	label: string;
	labels?: Translations;
	configSchema?: PluginNodeConfigSchema;
	eventTopic?: string;
	/** A trigger whose events carry no task (an opened issue). */
	taskless?: boolean;
}

export interface PluginNodeTypes {
	triggers: PluginNodeType[];
	conditions: PluginNodeType[];
	actions: PluginNodeType[];
}

// ── Trigger/condition/action config shapes ───────────────────────────────────

export interface TriggerConfig {
	status_id?: string;
	tag?: string;
	due_date_offset_minutes?: number;
	watched_task_ids?: string[];
	/** predecessor_done: the task the graph runs against once every watched
	 * task is done — a distinct task from its predecessors, re-evaluated
	 * using its own current state.
	 *
	 * Also used by cron and api_trigger: both fire on a basis unrelated to
	 * any specific task event, so — like predecessor_done — they need an
	 * explicit fixed task for the graph to run against. */
	target_task_id?: string;
	/** cron: a standard 5-field cron expression (minute hour day-of-month
	 * month day-of-week), evaluated in `timezone`. */
	cron_expression?: string;
	/** cron: IANA time zone the expression is evaluated in, e.g.
	 * "Asia/Tbilisi". Omitted means the server's zone (UTC). */
	timezone?: string;
	/** Narrows any of the four sprint_* trigger types to firing only for
	 * this one sprint. Omitted means "any sprint in the project". */
	sprint_id?: string;
	/** field_changed: which field to watch (see CHANGED_FIELDS). */
	field?: ChangedField;
}

/** The task fields a field_changed trigger can watch — the names the task
 * activity records, not the condition-field names. */
export const CHANGED_FIELDS = [
	"sprint",
	"due_date",
	"start_date",
	"title",
	"story_points",
	"reporter",
	"task_type",
	"parent_task",
	"description",
	"custom_fields",
] as const;
export type ChangedField = (typeof CHANGED_FIELDS)[number];

export type ConditionOperator =
	| "equals"
	| "not_equals"
	| "contains"
	| "greater_than"
	| "less_than"
	| "is_empty"
	| "is_not_empty";
export type ConditionField =
	| "status_id"
	| "task_type_id"
	| "importance"
	| "assignee_ids"
	| "tags"
	| "custom_field"
	| "title"
	| "story_points"
	| "sprint_id"
	| "parent_task_id"
	| "reporter_id"
	| "start_date"
	| "due_date"
	/** Number of subtasks the task has. */
	| "child_count"
	/** The five fields below evaluate against the walk's current sprint
	 * (set directly by a sprint_* trigger, or resolved via a task's own
	 * sprint_id) rather than the task — distinct from "sprint_id" above,
	 * which stays meaning "this task's sprint ID". */
	| "sprint_name"
	| "sprint_status"
	| "sprint_goal"
	| "sprint_start_date"
	| "sprint_end_date";

/** Which task a condition leaf or action operates on, relative to the
 * walk's own bound task — "self" (or omitted) is the walk's own task, the
 * default and every automation's behavior before this existed. The rest
 * resolve relative to that task: its linked tasks by relation type (the
 * same five directions the task-detail "Linked Tasks" section uses), its
 * parent, its children, or an explicit other task chosen by ID. */
export type TaskTargetKind =
	| "self"
	| "parent"
	| "children"
	| "siblings"
	| "blocks"
	| "is_blocked_by"
	| "relates_to"
	| "duplicates"
	| "is_duplicated_by"
	| "other";

/** Target kinds that can resolve to more than one task — a task can have
 * several children, or block/relate to/duplicate several other tasks. */
export const MULTI_VALUED_TARGET_KINDS: readonly TaskTargetKind[] = [
	"children",
	"siblings",
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
];

export interface TaskTarget {
	kind: TaskTargetKind;
	/** other: the explicit task to operate on, unrelated to the walk's own
	 * task. Unused for every other kind. */
	other_task_id?: string;
}

export interface ConditionLeaf {
	field: ConditionField;
	field_key?: string;
	operator?: ConditionOperator;
	value?: unknown;
	/** Retargets this leaf onto a task other than the walk's own bound task
	 * (omitted/self = evaluated against the walk's task directly). */
	target?: TaskTarget;
	/** How a MultiValued target's resolved tasks combine into one
	 * true/false: "all" requires every resolved task to satisfy the leaf;
	 * anything else (including omitted and "any") requires only one.
	 * Ignored unless target resolves to more than one task. */
	match_mode?: "any" | "all";
}

export const ELSE_HANDLE = "else";

// PLUGIN_CONDITION_TRUE_HANDLE is the source handle a plugin-contributed
// condition node's "matched" edge uses — mirrors the worker's
// pluginConditionTrueHandle (automation_consumer.go): a plugin condition is
// a boolean gate (Matched: true/false), not an N-branch switch, so it only
// ever needs this one handle plus the shared ELSE_HANDLE fallback.
export const PLUGIN_CONDITION_TRUE_HANDLE = "true";

export type ConditionTree =
	| ConditionLeaf
	| { op: "and" | "or" | "not"; children: ConditionTree[] };

export interface ConditionBranch {
	handle: string;
	label?: string;
	tree: ConditionTree | null;
}

export interface ConditionConfig {
	branches: ConditionBranch[];
}

// The Jev condition node type — routes on a typed decision from Jev (an AI
// decision API) instead of ConditionConfig's hand-written field comparison.
// Mirrors automationdom.JevConditionNodeType server-side.
export const JEV_CONDITION_NODE_TYPE = "jev_condition";

/** Which Jev question a Jev condition asks — mirrors automationdom's
 * JevAnswerX constants. Each has its own outgoing edge handles:
 *   - choice: one per option key (the key IS the handle)
 *   - score: one per level index ("0".."levels.length-1")
 *   - noul: PLUGIN_CONDITION_TRUE_HANDLE when the answer is a confident yes
 * plus the shared ELSE_HANDLE fallback for all three. */
export const JEV_ANSWER_TYPES = ["choice", "score", "noul"] as const;
export type JevAnswerType = (typeof JEV_ANSWER_TYPES)[number];

export const DEFAULT_JEV_CONFIDENCE_THRESHOLD = 0.6;
export const DEFAULT_JEV_NOUL_THRESHOLD = 0.5;

/** jev_condition's Node.Config. answer_type decides which of the other
 * fields apply. Mirrors automationdom.JevConditionConfig. */
export interface JevConditionConfig {
	answer_type?: JevAnswerType;
	instructions?: string;
	/** choice only: option key -> description of when to pick it. */
	options?: Record<string, string>;
	/** score only: ORDERED level descriptions, lowest first. */
	levels?: string[];
	/** choice and score. */
	confidence_threshold?: number;
	/** noul only. */
	true_threshold?: number;
}

/** ActionUpdateTask's config: every field change to apply, in one node —
 * replaces the old one-node-per-field actions (assign/set_status/
 * set_priority/add_tag/set_custom_field). A field left unset means "don't
 * touch it"; tags/custom_fields are full replacements, not merges (mirrors
 * the Go worker's TaskFieldUpdate). */
export interface TaskFieldUpdate {
	task_type_id?: string;
	status_id?: string;
	sprint_id?: string;
	parent_task_id?: string;
	title?: string;
	description?: unknown;
	importance?: number;
	story_points?: number;
	assignee_ids?: string[];
	reporter_id?: string;
	custom_fields?: Record<string, unknown>;
	start_date?: string;
	due_date?: string;
	tags?: string[];
	/** How tags / assignee_ids apply: "set" (replace the list, the default),
	 * "add" (keep the existing entries and add these) or "remove". */
	tags_mode?: ListMode;
	assignees_mode?: ListMode;
	/** Fields to empty (see CLEARABLE_FIELDS). */
	clear?: string[];
	/** Fields computed when the automation runs instead of a fixed value. */
	dynamic?: Record<string, DynamicValue>;
}

export type ListMode = "set" | "add" | "remove";

/** A value copied at run time: from the triggering task, its parent, or the
 * current date (dates only), optionally shifted by offset_days. */
export interface DynamicValue {
	source: "task" | "parent" | "now";
	/** Source field; omitted = the same field. */
	field?: string;
	offset_days?: number;
}

/** Fields update_task can clear. */
export const CLEARABLE_FIELDS = [
	"assignee_ids",
	"tags",
	"sprint_id",
	"story_points",
	"reporter_id",
	"start_date",
	"due_date",
	"parent_task_id",
] as const;

/** Fields that can be set dynamically, with the source fields each can read
 * (the first is the default: the same field). */
export const DYNAMIC_FIELD_SOURCES: Record<string, readonly string[]> = {
	assignee_ids: ["assignee_ids", "reporter_id"],
	reporter_id: ["reporter_id", "assignee_ids"],
	sprint_id: ["sprint_id"],
	importance: ["importance"],
	story_points: ["story_points"],
	start_date: ["start_date", "due_date"],
	due_date: ["due_date", "start_date"],
	tags: ["tags"],
	task_type_id: ["task_type_id"],
	status_id: ["status_id"],
};

/** create_task's new-task fields: every TaskFieldUpdate field except
 * parent_task_id (always the target task), with title required. */
export type TaskCreate = Omit<
	TaskFieldUpdate,
	"title" | "parent_task_id" | "tags_mode" | "assignees_mode" | "clear"
> & {
	title: string;
	/** Link the new task to its parent right after creating it; the type
	 * reads from the new task's side (blocks, relates_to, ...). */
	link?: LinkType;
};

export const LINK_TYPES = [
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
] as const;
export type LinkType = (typeof LINK_TYPES)[number];

export type NotifyRecipient = "assignees" | "reporter" | "parent_assignees";

/** ActionConfig payloads of add_comment, notify and link_task. */
export interface CommentAction {
	text: string;
}
export interface NotifyAction {
	recipients?: NotifyRecipient[];
	member_ids?: string[];
	message: string;
}
export interface LinkAction {
	type: LinkType;
	to: TaskTarget;
}

/** ActionUpdateSprint's config: every sprint-field change to apply, in one
 * node — the sprint-scoped counterpart to TaskFieldUpdate, applied to
 * whichever sprint the walk resolves (its own, for a sprint_* trigger, or
 * the triggering task's sprint_id). */
export interface SprintFieldUpdate {
	name?: string;
	start_date?: string;
	end_date?: string;
	goal?: string;
	status?: "planned" | "active" | "completed";
}

export interface ActionConfig {
	/** trigger_ai_agent: who runs the agent conversation — distinct from
	 * update.assignee_ids, which reassigns the task itself. */
	member_id?: string;
	message?: string;
	/** update_task: every task-field change to apply, in one node. */
	update?: TaskFieldUpdate;
	/** call_api: the outbound request to make when the walk reaches this node. */
	method?: string;
	url?: string;
	headers?: Record<string, string>;
	body?: string;
	/** Retargets this action onto a task other than the walk's own bound
	 * task (omitted/self = today's behavior). Not supported by call_api,
	 * which doesn't operate on a task at all. When target resolves to more
	 * than one task, the action fans out — applied once per resolved task. */
	target?: TaskTarget;
	/** wait: how long the graph walk pauses at this node before continuing
	 * to its outgoing edges. Required, must be > 0. */
	wait_minutes?: number;
	/** update_sprint: every sprint-field change to apply. */
	sprint_update?: SprintFieldUpdate;
	/** create_task: the new child task of the target task. title is a
	 * {{variable}} template, e.g. "{{task.title}} - Review". */
	create?: TaskCreate;
	/** add_comment / notify / link_task. */
	comment?: CommentAction;
	notify?: NotifyAction;
	link?: LinkAction;
	/** complete_sprint: where to move the sprint's non-done tasks (omitted =
	 * backlog). */
	move_to_sprint_id?: string;
}

// ── API calls ─────────────────────────────────────────────────────────────────

export const AUTOMATIONS_PAGE_SIZE = 50;

/** One page of a project's automations, newest first. `status` and `search`
 *  (a case-insensitive name match) narrow the list; follow next_cursor for
 *  further pages. */
export async function listAutomations(
	projectId: string,
	opts: {
		status?: AutomationStatus;
		search?: string;
		cursor?: string;
		pageSize?: number;
	} = {},
): Promise<AutomationListResult> {
	const params: Record<string, string | number> = {
		page_size: opts.pageSize ?? AUTOMATIONS_PAGE_SIZE,
	};
	if (opts.status) params.status = opts.status;
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (opts.cursor) params.cursor = opts.cursor;
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AutomationListResult>
	>(`/projects/${projectId}/automations`, { params });
	return data.data;
}

export async function createAutomation(
	projectId: string,
	payload: { name: string; description?: string },
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations`,
		payload,
	);
	return data.data;
}

export async function getAutomation(
	projectId: string,
	automationId: string,
): Promise<AutomationGraph> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AutomationGraph>
	>(`/projects/${projectId}/automations/${automationId}`);
	return data.data;
}

export async function updateAutomation(
	projectId: string,
	automationId: string,
	payload: { name?: string; description?: string },
): Promise<Automation> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}`,
		payload,
	);
	return data.data;
}

export async function deleteAutomation(
	projectId: string,
	automationId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}`,
	);
}

export async function activateAutomation(
	projectId: string,
	automationId: string,
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}/activate`,
	);
	return data.data;
}

export async function deactivateAutomation(
	projectId: string,
	automationId: string,
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}/deactivate`,
	);
	return data.data;
}

export async function addAutomationNode(
	projectId: string,
	automationId: string,
	payload: {
		kind: NodeKind;
		type: string;
		config: Record<string, unknown>;
		pos_x: number;
		pos_y: number;
	},
): Promise<AutomationNode> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AutomationNode>
	>(`/projects/${projectId}/automations/${automationId}/nodes`, payload);
	return data.data;
}

export async function updateAutomationNode(
	projectId: string,
	automationId: string,
	nodeId: string,
	payload: {
		config?: Record<string, unknown>;
		pos_x?: number;
		pos_y?: number;
	},
): Promise<AutomationNode> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AutomationNode>
	>(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}`,
		payload,
	);
	return data.data;
}

export async function removeAutomationNode(
	projectId: string,
	automationId: string,
	nodeId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}`,
	);
}

export interface WebhookTokenResponse {
	id: string;
	token_prefix: string;
	created_at: string;
	last_used_at: string | null;
}

/** Token is present only on this response — shown once, never retrievable
 * again afterward. */
export interface CreateWebhookTokenResponse extends WebhookTokenResponse {
	token: string;
}

export async function generateWebhookToken(
	projectId: string,
	automationId: string,
	nodeId: string,
): Promise<CreateWebhookTokenResponse> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<CreateWebhookTokenResponse>
	>(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}/webhook-token`,
	);
	return data.data;
}

export async function addAutomationEdge(
	projectId: string,
	automationId: string,
	payload: {
		source_node_id: string;
		source_handle?: string | null;
		target_node_id: string;
	},
): Promise<AutomationEdge> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AutomationEdge>
	>(`/projects/${projectId}/automations/${automationId}/edges`, payload);
	return data.data;
}

export async function removeAutomationEdge(
	projectId: string,
	automationId: string,
	edgeId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}/edges/${edgeId}`,
	);
}

export const AUTOMATION_RUNS_PAGE_SIZE = 50;

/** One page of an automation's run history, newest first; follow next_cursor
 *  for older runs. */
export async function listAutomationRuns(
	projectId: string,
	automationId: string,
	cursor?: string,
): Promise<{ items: AutomationRun[]; next_cursor?: string | null }> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AutomationRun[]; next_cursor?: string | null }>
	>(`/projects/${projectId}/automations/${automationId}/runs`, {
		params: {
			page_size: AUTOMATION_RUNS_PAGE_SIZE,
			...(cursor ? { cursor } : {}),
		},
	});
	return data.data;
}

export async function listAutomationRunSteps(
	projectId: string,
	automationId: string,
	runId: string,
): Promise<AutomationRunStep[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AutomationRunStep[] }>
	>(`/projects/${projectId}/automations/${automationId}/runs/${runId}/steps`);
	return data.data.items;
}

export async function getAutomationDependencyMap(
	projectId: string,
): Promise<DependencyMapEntry[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: DependencyMapEntry[] }>
	>(`/projects/${projectId}/automation-dependency-map`);
	return data.data.items;
}

export async function getPluginNodeTypes(
	projectId: string,
): Promise<PluginNodeTypes> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<PluginNodeTypes>
	>(`/projects/${projectId}/automation-plugin-node-types`);
	return data.data;
}

// ── Query Options ─────────────────────────────────────────────────────────────

export const automationsQueryOptions = (
	projectId: string,
	status?: AutomationStatus,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "automations", { status }],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAutomations(projectId, { status, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

export const automationQueryOptions = (
	projectId: string,
	automationId: string,
) =>
	queryOptions({
		queryKey: ["projects", projectId, "automations", automationId],
		queryFn: () => getAutomation(projectId, automationId),
	});

export const automationRunsQueryOptions = (
	projectId: string,
	automationId: string,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "automations", automationId, "runs"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAutomationRuns(projectId, automationId, pageParam),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

export const automationRunStepsQueryOptions = (
	projectId: string,
	automationId: string,
	runId: string,
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"automations",
			automationId,
			"runs",
			runId,
			"steps",
		],
		queryFn: () => listAutomationRunSteps(projectId, automationId, runId),
	});

export const automationDependencyMapQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "automation-dependency-map"],
		queryFn: () => getAutomationDependencyMap(projectId),
	});

export const pluginNodeTypesQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "automation-plugin-node-types"],
		queryFn: () => getPluginNodeTypes(projectId),
	});
