import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import { getMemberDirectory } from "./member-directory";
import type { ProjectMember } from "./project-api";

// ── Shapes ────────────────────────────────────────────────────────────────────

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

/** One page of a project's sprints. `total_count` covers every sprint that
 *  matches the filters, not just this page. */
export interface SprintListResult {
	items: Sprint[];
	page_size: number;
	next_cursor: string | null;
	total_count: number;
}

export interface ListSprintsOptions {
	/** Only sprints in one of these statuses. */
	status?: SprintStatus[];
	/** Words that must all appear in the sprint name. */
	search?: string;
	/** Only these sprints (at most 100) — a batch lookup. */
	ids?: string[];
	/** "name" (default) or "recent" (last updated first). */
	sort?: "name" | "recent";
	cursor?: string;
	pageSize?: number;
}

export const SPRINTS_PAGE_SIZE = 30;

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
	/** Direct-child aggregates, present on list responses (absent = none). */
	subtask_count?: number;
	subtask_done_count?: number;
	created_at: string;
	updated_at: string;
	// "manual" (default) or "auto" — see the assignees PropertyField in
	// properties-panel.tsx, which shows an "Auto" toggle instead of the
	// member picker when this is "auto".
	assignment_mode: "manual" | "auto";
	/** Row version, bumped by the server on every update (see cache-patch.ts). */
	version?: number;
	/** The people behind assignee_ids / reporter_id. The list endpoints embed
	 *  them (include=assignees,reporter); everywhere else they are absent. */
	assignees?: ProjectMember[];
	reporter?: ProjectMember | null;
}

export interface TaskListResult {
	items: Task[];
	page_size: number;
	next_cursor?: string | null;
	total_count?: number;
	field_sum?: number | null;
}

export interface TaskPosition {
	view_id: string;
	task_id: string;
	position: number;
	group_key?: string | null;
}

interface TaskPositionListResult {
	items: TaskPosition[];
}

// ── View types ─────────────────────────────────────────────────────────────────
export type ViewType =
	| "table"
	| "board"
	| "gantt"
	| "plugin"
	| "note"
	| "calendar";

/** The time span one step of the Gantt chart's scale covers. */
export type GanttZoom = "day" | "week" | "month" | "quarter" | "year";

/** The span of days the Calendar view's grid shows at once. */
export type CalendarMode = "month" | "week" | "day";

/** The dates that place a task on the Calendar view's grid. */
export type CalendarDateField = "start_and_due" | "start_date" | "due_date";

/**
 * A single entry in a FilterConfig's `items` map.
 * - `true`  → include this item / group
 * - `false` → exclude this item / group
 * - `FilterConfig` → recursively apply a sub-selector (used for named groups
 *   such as `"normal"` in task-type filters)
 */
export type FilterEntry = boolean | FilterConfig;

/**
 * A generic, recursive filter selector stored per view dimension.
 *
 * - `all: true`  → include everything by default; `items` act as exclusion overrides.
 * - `all: false` → include nothing by default; `items` act as inclusions.
 *
 * Item keys are either entity IDs (UUIDs) or named virtual groups.
 * The `"normal"` key in a task-types filter expands client-side to all
 * non-system type IDs, enabling dynamic inclusion without hard-coded snapshots.
 */
export interface FilterConfig {
	all: boolean;
	items?: Record<string, FilterEntry>;
}

/**
 * A per-custom-field filter selector stored inside a view's filters, keyed by
 * the target custom field's `field_key`. Which members are meaningful depends
 * on the field's type (looked up from its `CustomFieldDefinition` at resolve
 * time, not stored here):
 * - `select` / `multi_select` / `boolean` → `selector` (matches ANY of the
 *   resolved option values, same recursive semantics as `FilterConfig`)
 * - `number` → `min` / `max` (inclusive range; either may be unset)
 * - `date` → `after` / `before` (inclusive range, "YYYY-MM-DD"; either may be unset)
 * - `text` / `url` / `long_text` → `contains` (case-insensitive substring match)
 */
export interface CustomFieldFilterConfig {
	selector?: FilterConfig;
	min?: number;
	max?: number;
	after?: string;
	before?: string;
	contains?: string;
}

/** An inclusive date range filter, "YYYY-MM-DD"; either bound may be unset. */
export interface DateRangeFilter {
	after?: string;
	before?: string;
}

/** An inclusive numeric range filter; either bound may be unset. */
export interface NumberRangeFilter {
	min?: number;
	max?: number;
}

/**
 * Per-view filter configuration stored in the database.
 * Each dimension uses an optional FilterConfig selector; absent means no filter
 * (include everything) for that dimension.
 */
export interface ViewFilters {
	task_types?: FilterConfig;
	statuses?: FilterConfig;
	assignees?: FilterConfig;
	reporters?: FilterConfig;
	sprints?: FilterConfig;
	custom_fields?: Record<string, CustomFieldFilterConfig>;
	start_date?: DateRangeFilter;
	due_date?: DateRangeFilter;
	story_points?: NumberRangeFilter;
	/**
	 * Selected priority bucket indices (0=None, 1=Low, 2=Medium, 3=High,
	 * 4=Critical — see priority.ts). Resolved into concrete importance ranges
	 * client-side (via getImportanceBucketBounds) before querying, so
	 * non-contiguous selections like "Low or Critical" work correctly.
	 */
	importance?: number[];
	/** Matches tasks that have ANY of these tag values. */
	tags?: string[];
}

/**
 * The resolved (query-ready) shape of a single custom field filter, sent to
 * the API as part of `custom_field_filters`. Unlike `CustomFieldFilterConfig`,
 * `values` is already an explicit list — any `selector` FilterConfig has been
 * resolved client-side against the field's option values.
 */
export interface CustomFieldFilterQuery {
	values?: string[];
	min?: number;
	max?: number;
	after?: string;
	before?: string;
	contains?: string;
}

export interface ViewConfig {
	fields?: string[];
	column_by?: string;
	swimlanes?: string;
	sort_by?: string;
	field_sum?: string;
	slice_by?: string;
	filters?: ViewFilters;
	collapsed_columns?: string[];
	/** Table / Timeline: how subtasks are shown. Unset means "collapsed". */
	subtask_mode?: "collapsed" | "expanded" | "hidden";
	/** Gantt: the time scale. Unset falls back to the view's default ("week"). */
	gantt_zoom?: GanttZoom;
	/** Gantt: whether "blocks" links are drawn as arrows. Unset means "shown". */
	gantt_dependencies?: "shown" | "hidden";
	/** Calendar: the grid. Unset falls back to the view's default ("month"). */
	calendar_mode?: CalendarMode;
	/** Calendar: the dates that place a task. Unset means "start_and_due". */
	calendar_date_field?: CalendarDateField;
	/** Saved number of tasks to fetch when paginating further ("load more") within this view. Unset falls back to a fixed default. */
	page_size?: number;
	/** Saved number of tasks to fetch on the first load of this view, independent of page_size. Unset falls back to the layout's default. */
	initial_page_size?: number;
	/**
	 * The fields offered in the quick filter bar above the view, in order: a
	 * built-in key ("assignee", "reporter", "type", "status", "epic", "sprint",
	 * "priority", "tags", "start_date", "due_date", "story_points") or "cf:<field_key>" for a
	 * custom field. Unset falls back to assignee, type, status and epic.
	 */
	quick_filters?: string[];
	/** Populated only for plugin views (view_type = "plugin") */
	plugin_manifest_id?: string;
	plugin_component?: string;
}

/** "Note" views hold documents (notes) instead of tasks. */
export type ViewLayout =
	| "Board"
	| "Table"
	| "Gantt"
	| "Plugin"
	| "Note"
	| "Calendar";

// ── Filter resolver helpers ───────────────────────────────────────────────────

/**
 * Resolves a generic FilterConfig to an array of IDs from `allIds`.
 * Does not handle virtual group keys — use domain-specific resolvers for those.
 */
export function resolveFilterConfig(
	config: FilterConfig,
	allIds: string[],
): string[] {
	const included = new Set<string>(config.all ? allIds : []);
	for (const [key, entry] of Object.entries(config.items ?? {})) {
		const include = entry === true || (typeof entry === "object" && entry.all);
		if (include) included.add(key);
		else included.delete(key);
	}
	return Array.from(included);
}

/**
 * Resolves a task-types FilterConfig to an explicit list of task type IDs.
 *
 * The virtual key `"normal"` expands to all non-system type IDs so newly
 * created task types are automatically included without updating stored views.
 */
export function resolveTaskTypeFilter(
	config: FilterConfig,
	taskTypes: { id: string; is_system?: boolean }[],
): string[] {
	const normalTypeIds = taskTypes.filter((t) => !t.is_system).map((t) => t.id);
	const allIds = taskTypes.map((t) => t.id);

	const included = new Set<string>(config.all ? allIds : []);

	for (const [key, entry] of Object.entries(config.items ?? {})) {
		if (key === "normal") {
			if (entry === true) {
				for (const id of normalTypeIds) included.add(id);
			} else if (entry === false) {
				for (const id of normalTypeIds) included.delete(id);
			} else {
				// Nested FilterConfig: resolve within the normal-type subset
				const subIds = resolveFilterConfig(entry, normalTypeIds);
				if (config.all) {
					// Replace the normal-type portion with the sub-config result
					for (const id of normalTypeIds) included.delete(id);
				}
				for (const id of subIds) included.add(id);
			}
		} else {
			// Direct UUID key
			const include =
				entry === true || (typeof entry === "object" && entry.all);
			if (include) included.add(key);
			else included.delete(key);
		}
	}

	return Array.from(included);
}

export interface InteractionView {
	id: string;
	name: string;
	view_type: ViewType;
	layout: ViewLayout;
	config?: ViewConfig;
	position: number;
	/** True when `config` is this user's personal override, not what other project members see. */
	is_personalized: boolean;
	/** The project-shared default (equal to `config` when `is_personalized` is false). */
	shared_config: ViewConfig;
}

// ── View shape helpers ─────────────────────────────────────────────────────────
function viewTypeToLayout(vt: ViewType): ViewLayout {
	if (vt === "board") return "Board";
	if (vt === "gantt") return "Gantt";
	if (vt === "plugin") return "Plugin";
	if (vt === "note") return "Note";
	if (vt === "calendar") return "Calendar";
	return "Table";
}

export function layoutToViewType(l: ViewLayout): ViewType {
	if (l === "Board") return "board";
	if (l === "Gantt") return "gantt";
	if (l === "Plugin") return "plugin";
	if (l === "Note") return "note";
	if (l === "Calendar") return "calendar";
	return "table";
}

function mapView(raw: Omit<InteractionView, "layout">): InteractionView {
	return { ...raw, layout: viewTypeToLayout(raw.view_type) };
}

// ── View API ──────────────────────────────────────────────────────────────────
interface ViewListResult {
	items: Omit<InteractionView, "layout">[];
}

// ── Unified context-based View API ───────────────────────────────────────────

export type ViewsContext = "sprint" | "backlog" | "timeline";

function viewsContextQuery(
	context: ViewsContext,
	sprintId?: string | null,
): string {
	if (context === "sprint" && sprintId)
		return `context=sprint&sprint_id=${sprintId}`;
	return `context=${context}`;
}

export async function listViewsByContext(
	projectId: string,
	context: ViewsContext,
	sprintId?: string | null,
): Promise<InteractionView[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ViewListResult>
	>(`/projects/${projectId}/views?${viewsContextQuery(context, sprintId)}`);
	return data.data.items.map(mapView);
}

export async function createViewByContext(
	projectId: string,
	context: ViewsContext,
	payload: { name: string; view_type: ViewType; config?: ViewConfig },
	sprintId?: string | null,
): Promise<InteractionView> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<Omit<InteractionView, "layout">>
	>(
		`/projects/${projectId}/views?${viewsContextQuery(context, sprintId)}`,
		payload,
	);
	return mapView(data.data);
}

export async function updateViewById(
	projectId: string,
	viewId: string,
	payload: Partial<{
		name: string;
		view_type: ViewType;
		config: ViewConfig;
		position: number;
	}>,
): Promise<InteractionView> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<Omit<InteractionView, "layout">>
	>(`/projects/${projectId}/views/${viewId}`, payload);
	return mapView(data.data);
}

/**
 * Persist the current user's PERSONAL view config (settings & filters).
 *
 * Unlike {@link updateViewById}, which mutates the project-shared view row,
 * this targets a per-user override so a member's sort/filter/field choices
 * never leak to other members. Reads (list/get views) already return the
 * caller's effective config, so the shape is identical to a shared view.
 */
export async function updateMyViewConfig(
	projectId: string,
	viewId: string,
	config: ViewConfig,
): Promise<InteractionView> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<Omit<InteractionView, "layout">>
	>(`/projects/${projectId}/views/${viewId}/config`, { config });
	return mapView(data.data);
}

/**
 * Clear the current user's PERSONAL view config, reverting them to the
 * shared default (see {@link updateMyViewConfig}). Never touches the shared
 * view or other members.
 */
export async function clearMyViewConfig(
	projectId: string,
	viewId: string,
): Promise<InteractionView> {
	const { data } = await apiClient.instance.delete<
		SuccessEnvelope<Omit<InteractionView, "layout">>
	>(`/projects/${projectId}/views/${viewId}/config`);
	return mapView(data.data);
}

export async function deleteViewById(
	projectId: string,
	viewId: string,
): Promise<void> {
	await apiClient.instance.delete(`/projects/${projectId}/views/${viewId}`);
}

export async function reorderViewsByContext(
	projectId: string,
	context: ViewsContext,
	viewIds: string[],
	sprintId?: string | null,
): Promise<void> {
	await apiClient.instance.put(
		`/projects/${projectId}/views/positions?${viewsContextQuery(context, sprintId)}`,
		{ view_ids: viewIds },
	);
}

export async function bulkMoveViewTaskPositions(
	projectId: string,
	viewId: string,
	items: Array<{
		task_id: string;
		position: number;
		group_key?: string | null;
	}>,
): Promise<void> {
	await apiClient.instance.put(
		`/projects/${projectId}/views/${viewId}/task-positions`,
		{ items },
	);
}

export const viewsByContextQueryOptions = (
	projectId: string,
	context: ViewsContext,
	sprintId?: string | null,
) => {
	const queryKey = [
		"projects",
		projectId,
		"views",
		{ context, sprintId: sprintId ?? undefined },
	] as const;
	return queryOptions({
		queryKey,
		queryFn: () => listViewsByContext(projectId, context, sprintId),
		staleTime: 30_000,
	});
};

// ── Sprint API ────────────────────────────────────────────────────────────────

/** One page of a project's sprints. */
export async function listSprints(
	projectId: string,
	opts: ListSprintsOptions = {},
): Promise<SprintListResult> {
	const params: Record<string, string | number> = {
		page_size: opts.pageSize ?? SPRINTS_PAGE_SIZE,
	};
	if (opts.status?.length) params.status = opts.status.join(",");
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (opts.ids?.length) params.ids = opts.ids.join(",");
	if (opts.sort) params.sort = opts.sort;
	if (opts.cursor) params.cursor = opts.cursor;
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SprintListResult>
	>(`/projects/${projectId}/sprints`, { params });
	return data.data;
}

export async function getSprint(
	projectId: string,
	sprintId: string,
): Promise<Sprint> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Sprint>>(
		`/projects/${projectId}/sprints/${sprintId}`,
	);
	return data.data;
}

export interface CreateSprintPayload {
	name: string;
	status?: SprintStatus;
	goal?: string | null;
	start_date?: string | null;
	end_date?: string | null;
}

export async function createSprint(
	projectId: string,
	payload: CreateSprintPayload,
): Promise<Sprint> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Sprint>>(
		`/projects/${projectId}/sprints`,
		payload,
	);
	return data.data;
}

export interface UpdateSprintPayload {
	name?: string;
	status?: SprintStatus;
	goal?: string | null;
	start_date?: string | null;
	end_date?: string | null;
}

export async function updateSprint(
	projectId: string,
	sprintId: string,
	payload: UpdateSprintPayload,
): Promise<Sprint> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Sprint>>(
		`/projects/${projectId}/sprints/${sprintId}`,
		payload,
	);
	return data.data;
}

export interface CompleteSprintPayload {
	move_to_sprint_id?: string | null;
}

export async function completeSprint(
	projectId: string,
	sprintId: string,
	payload: CompleteSprintPayload = {},
): Promise<Sprint> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Sprint>>(
		`/projects/${projectId}/sprints/${sprintId}/complete`,
		payload,
	);
	return data.data;
}

// Deletes a sprint. Its tasks are unassigned (their sprint_id is set to null,
// so they return to the product backlog) and any sprint-scoped views are
// removed; the tasks themselves are not deleted.
export async function deleteSprint(
	projectId: string,
	sprintId: string,
): Promise<void> {
	await apiClient.instance.delete(`/projects/${projectId}/sprints/${sprintId}`);
}

// ── Task API ──────────────────────────────────────────────────────────────────

export interface ListTasksOptions {
	sprintId?: string | null;
	sprintIds?: string[];
	statusId?: string;
	statusIds?: string[];
	assigneeId?: string;
	assigneeIds?: string[];
	assigneeNull?: boolean;
	reporterIds?: string[];
	taskTypeIds?: string[];
	taskTypeNull?: boolean;
	parentTaskId?: string;
	/** Keep the tasks under any of these epics, however deep (the API walks
	 *  three levels of subtasks by default). Combines with the sprint filters. */
	epicIds?: string[];
	/** Keep the tasks under no epic; with `epicIds`, a task matching either. */
	epicNull?: boolean;
	/** Omit tasks whose parent is a non-Epic task — they are listed nested
	 *  under that parent instead. */
	excludeSubtasks?: boolean;
	pageSize?: number;
	cursor?: string;
	/** When set to a field key (e.g. "story_points" or a custom field key), the API returns
	 *  the total sum of that field across all matching tasks in the `field_sum` response field. */
	sumField?: string;
	/** Sort key to pass to the API.  "manual" and custom-field sorts are handled
	 *  client-side only and must not be forwarded; all other recognised keys are
	 *  sent as `sort_by` so the database applies the correct ORDER BY. */
	sortBy?: string;
	/** When provided for a manual-sort view, passed as view_id so the backend
	 *  can JOIN view_task_positions and return tasks in saved position order. */
	viewId?: string;
	/** Free-text search matched server-side against title and "#<task_number>". */
	search?: string;
	/** Resolved per-custom-field filter criteria, keyed by field key. Sent as a single JSON query param since fields are dynamic per project. */
	customFieldFilters?: Record<string, CustomFieldFilterQuery>;
	/** Inclusive start_date range, "YYYY-MM-DD". */
	startDateAfter?: string;
	startDateBefore?: string;
	/** Inclusive due_date range, "YYYY-MM-DD". */
	dueDateAfter?: string;
	dueDateBefore?: string;
	/** Calendar window, "YYYY-MM-DD", both ends inclusive: only the tasks
	 *  placed on at least one of its days, so a task spanning the window
	 *  matches even when neither of its dates is inside. */
	scheduledFrom?: string;
	scheduledTo?: string;
	/** Only the tasks the calendar places nowhere (never with a window). */
	unscheduled?: boolean;
	/** The dates that place a task for scheduledFrom/To and unscheduled;
	 *  unset means both, spanning start_date to due_date. */
	scheduledBy?: CalendarDateField;
	/** Inclusive story_points range. */
	storyPointsMin?: number;
	storyPointsMax?: number;
	/** Inclusive importance ranges (OR'd together), resolved from selected priority buckets. */
	importanceRanges?: { min: number; max: number }[];
	/** Matches tasks with ANY of these tag values. */
	tags?: string[];
	/** Narrows the list to one group (column) of a group-by dimension: `groupBy`
	 *  is the column_by value (status, sprint, assignee, reporter, type,
	 *  importance, tags or a custom field key) and `groupKey` the column's key —
	 *  an entity id, importance bucket, tag, custom field value, or one of the
	 *  "no value" sentinels (`__none`, `__backlog`, `__unassigned`). */
	groupBy?: string;
	groupKey?: string;
	/** Narrows the list to one swimlane of a task view. Unlike a group, a task
	 *  with several values is only in the lane of its first one. */
	swimlaneBy?: string;
	swimlaneKey?: string;
}

/** How many columns the API lists at most (see `truncated`). */
export const MAX_COLUMNS = 100;

/** The columns of a group-by dimension; `truncated` when more exist than listed. */
export interface TaskColumnList {
	columns: TaskColumn[];
	truncated: boolean;
}

/** A column of a group-by dimension whose columns come from the data. */
export interface TaskColumn {
	key: string;
	label: string;
	/** Tasks in the column among those the request's filters match. */
	count: number;
}

/** The people (assignees, reporter) the task list embeds in each task. Every
 *  list the UI renders asks for them, so rows can show names and avatars
 *  without a members request. */
const TASK_INCLUDE = "assignees,reporter";

/** Hands the people embedded in a page of tasks to the member directory, so
 *  id → member lookups elsewhere on the screen resolve without a request. */
function seedTaskPeople(tasks: Task[]): void {
	const byProject = new Map<string, ProjectMember[]>();
	for (const t of tasks) {
		const people = [
			...(t.assignees ?? []),
			...(t.reporter ? [t.reporter] : []),
		];
		if (people.length === 0) continue;
		const list = byProject.get(t.project_id);
		if (list) list.push(...people);
		else byProject.set(t.project_id, people);
	}
	for (const [projectId, people] of byProject) {
		getMemberDirectory(projectId).seedEmbedded(people);
	}
}

function buildTaskQueryParams(opts: ListTasksOptions = {}) {
	const params: Record<string, string | number | boolean> = {
		include: TASK_INCLUDE,
	};
	params.page_size = opts.pageSize ?? 20;
	if (opts.cursor) params.cursor = opts.cursor;
	if (opts.sprintId === null) params.sprint_id = "null";
	else if (opts.sprintId) params.sprint_id = opts.sprintId;
	if (opts.sprintIds && opts.sprintIds.length > 0)
		params.sprint_ids = opts.sprintIds.join(",");
	if (opts.statusId) params.status_id = opts.statusId;
	if (opts.statusIds && opts.statusIds.length > 0)
		params.status_ids = opts.statusIds.join(",");
	if (opts.assigneeNull) {
		params.assignee_id = "null";
		if (opts.assigneeIds && opts.assigneeIds.length > 0)
			params.assignee_ids = opts.assigneeIds.join(",");
	} else if (opts.assigneeId) {
		params.assignee_id = opts.assigneeId;
	} else if (opts.assigneeIds && opts.assigneeIds.length > 0) {
		params.assignee_ids = opts.assigneeIds.join(",");
	}
	if (opts.reporterIds && opts.reporterIds.length > 0)
		params.reporter_ids = opts.reporterIds.join(",");
	if (opts.taskTypeNull) params.task_type_id = "null";
	else if (opts.taskTypeIds && opts.taskTypeIds.length > 0)
		params.task_type_ids = opts.taskTypeIds.join(",");
	if (opts.parentTaskId) params.parent_task_id = opts.parentTaskId;
	if (opts.excludeSubtasks) params.exclude_subtasks = true;
	if (opts.epicIds && opts.epicIds.length > 0)
		params.epic_ids = opts.epicIds.join(",");
	if (opts.epicNull) params.epic_id = "null";
	if (opts.sumField && opts.sumField !== "count")
		params.sum_field = opts.sumField;
	// For non-manual sorts, pass sort_by to the backend so the database applies the
	// correct ORDER BY. For manual sort (explicit "manual" or empty string), do not
	// pass sort_by - the backend will use view_position ordering when view_id is provided.
	if (opts.sortBy && opts.sortBy !== "manual" && opts.sortBy !== "") {
		params.sort_by = opts.sortBy;
	}
	if (opts.viewId) {
		params.view_id = opts.viewId;
	}
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (
		opts.customFieldFilters &&
		Object.keys(opts.customFieldFilters).length > 0
	) {
		params.custom_field_filters = JSON.stringify(opts.customFieldFilters);
	}
	if (opts.startDateAfter) params.start_date_after = opts.startDateAfter;
	if (opts.startDateBefore) params.start_date_before = opts.startDateBefore;
	if (opts.dueDateAfter) params.due_date_after = opts.dueDateAfter;
	if (opts.dueDateBefore) params.due_date_before = opts.dueDateBefore;
	if (opts.scheduledFrom) params.scheduled_from = opts.scheduledFrom;
	if (opts.scheduledTo) params.scheduled_to = opts.scheduledTo;
	if (opts.unscheduled) params.unscheduled = true;
	if (
		opts.scheduledBy &&
		(opts.scheduledFrom || opts.scheduledTo || opts.unscheduled)
	)
		params.scheduled_by = opts.scheduledBy;
	if (opts.storyPointsMin != null)
		params.story_points_min = opts.storyPointsMin;
	if (opts.storyPointsMax != null)
		params.story_points_max = opts.storyPointsMax;
	if (opts.importanceRanges && opts.importanceRanges.length > 0) {
		params.importance_ranges = JSON.stringify(opts.importanceRanges);
	}
	if (opts.tags && opts.tags.length > 0) params.tags = opts.tags.join(",");
	if (opts.groupBy && opts.groupKey !== undefined) {
		params.group_by = opts.groupBy;
		params.group_key = opts.groupKey;
	}
	if (opts.swimlaneBy && opts.swimlaneKey !== undefined) {
		params.swimlane_by = opts.swimlaneBy;
		params.swimlane_key = opts.swimlaneKey;
	}
	return params;
}

/** Every distinct tag used by a task in the project, alphabetically — the
 *  pool a tag picker offers so people reuse existing tags. */
export async function listProjectTags(projectId: string): Promise<string[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: string[] }>
	>(`/projects/${projectId}/tasks/tags`);
	return data.data.items;
}

export const projectTagsQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "task-tags"],
		queryFn: () => listProjectTags(projectId),
		staleTime: 30 * 1000,
	});

/** One cell's own depth, kept over a refetch of the view. */
export interface TaskViewCellLimit {
	column: string;
	swimlane: string;
	limit: number;
}

export interface TaskViewOptions
	extends Omit<ListTasksOptions, "cursor" | "pageSize"> {
	columnBy: string;
	/** Unset for a view without swimlanes. */
	swimlaneBy?: string;
	/** Tasks each cell starts with. */
	limit: number;
	/** Only these columns' cells; a data-driven column_by ignores it. */
	columnKeys?: string[];
}

export interface TaskViewColumn {
	key: string;
	/** Only for the columns that come from the data. */
	label?: string;
	total: number;
	field_sum?: number | null;
}

export interface TaskViewCell {
	column: string;
	/** `__all` in a view without swimlanes. */
	swimlane: string;
	items: Task[];
	total: number;
	next_cursor?: string | null;
}

/** A board or table view: the first tasks of each non-empty column × swimlane
 *  cell. */
export interface TaskViewResult {
	columns: TaskViewColumn[];
	swimlanes: { key: string; label: string }[];
	cells: TaskViewCell[];
	/** More data-driven columns exist than MAX_COLUMNS. */
	truncated: boolean;
	/** More data-driven swimlanes exist than `swimlanes` lists. */
	swimlanes_truncated?: boolean;
}

/** The most tasks the API returns for one cell of a view. */
export const MAX_VIEW_CELL_LIMIT = 1000;

export async function getTaskView(
	projectId: string,
	{ columnBy, swimlaneBy, limit, columnKeys, ...filters }: TaskViewOptions,
	cellLimits: TaskViewCellLimit[] = [],
): Promise<TaskViewResult> {
	const { page_size: _p, ...params } = buildTaskQueryParams(filters);
	params.column_by = columnBy;
	params.limit = limit;
	if (swimlaneBy) params.swimlane_by = swimlaneBy;
	if (columnKeys) params.column_keys = JSON.stringify(columnKeys);
	if (cellLimits.length > 0) params.cell_limits = JSON.stringify(cellLimits);
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskViewResult>
	>(`/projects/${projectId}/tasks/view`, { params });
	seedTaskPeople(data.data.cells.flatMap((cell) => cell.items));
	return data.data;
}

export async function listAllTasks(
	projectId: string,
	opts: ListTasksOptions = {},
): Promise<TaskListResult> {
	const params = buildTaskQueryParams(opts);
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskListResult>
	>(`/projects/${projectId}/tasks`, { params });
	seedTaskPeople(data.data.items);
	return data.data;
}

/** Number of tasks matching the given filters, via the dedicated count
 *  endpoint — no task rows are fetched. */
export async function countTasks(
	projectId: string,
	opts: ListTasksOptions = {},
): Promise<number> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ total_count: number }>
	>(`/projects/${projectId}/tasks/count`, {
		params: (({ page_size: _p, cursor: _c, include: _i, ...rest }) => rest)(
			buildTaskQueryParams(opts),
		),
	});
	return data.data.total_count;
}

export async function listSprintTasks(
	projectId: string,
	sprintId: string,
	opts: ListTasksOptions = {},
): Promise<TaskListResult> {
	return listAllTasks(projectId, {
		...opts,
		sprintId,
	});
}

// Large enough that one page usually holds everything assigned to a person:
// the home page's status filter counts, "Due soon" card, and header summary
// are all derived from the loaded pages. The server caps page_size at 100.
export const ASSIGNED_TASKS_PAGE_SIZE = 50;

/** Open tasks assigned to the current user across every project they belong
 *  to — backs the home page "My Tasks" widget. Cursor-paginated the same way
 *  as listAllTasks; the server always sorts by importance (highest first,
 *  ties broken by created_at ascending) and excludes done-category tasks. */
export async function listAssignedTasks(
	opts: { cursor?: string; pageSize?: number } = {},
): Promise<TaskListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskListResult>
	>("/users/me/tasks", {
		params: {
			cursor: opts.cursor,
			page_size: opts.pageSize ?? ASSIGNED_TASKS_PAGE_SIZE,
			include: TASK_INCLUDE,
		},
	});
	seedTaskPeople(data.data.items);
	return data.data;
}

// No refetchInterval — the home page is a landing spot, not a live board;
// the query just re-fetches on next visit/focus like the rest of the page.
export const assignedTasksQueryOptions = () =>
	infiniteQueryOptions({
		queryKey: ["users", "me", "tasks"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAssignedTasks({ cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

export interface WaitingTasksResult {
	items: Task[];
	page_size: number;
	has_more: boolean;
}

/** Open tasks across every project the current user can access, ordered by
 *  updated_at ascending (least recently active first) — backs the home page
 *  "Waiting tasks" widget. Single page by design: the server caps at
 *  page_size (max 100) and reports has_more. */
export async function listWaitingTasks(
	opts: { pageSize?: number } = {},
): Promise<WaitingTasksResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<WaitingTasksResult>
	>("/users/me/waiting-tasks", {
		params: {
			page_size: opts.pageSize ?? WAITING_TASKS_PAGE_SIZE,
			include: TASK_INCLUDE,
		},
	});
	seedTaskPeople(data.data.items);
	return data.data;
}

export const WAITING_TASKS_PAGE_SIZE = 10;

export const waitingTasksQueryOptions = (pageSize: number) =>
	queryOptions({
		queryKey: ["users", "me", "waiting-tasks", pageSize],
		queryFn: () => listWaitingTasks({ pageSize }),
	});

export async function createTask(
	projectId: string,
	payload: {
		title: string;
		status_id?: string | null;
		sprint_id?: string | null;
		task_type_id?: string | null;
		assignee_ids?: string[];
		parent_task_id?: string | null;
		start_date?: string | null;
		due_date?: string | null;
		description?: unknown[] | null;
	},
): Promise<Task> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Task>>(
		`/projects/${projectId}/tasks`,
		payload,
	);
	return data.data;
}

export async function getTask(
	projectId: string,
	taskId: string,
): Promise<Task> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Task>>(
		`/projects/${projectId}/tasks/${taskId}`,
	);
	return data.data;
}

export const TASK_KEY_RE = /^[A-Za-z0-9]{1,10}-[1-9][0-9]*$/;

export function isTaskKey(value: string): boolean {
	return TASK_KEY_RE.test(value.trim());
}

/** Shareable URL for a task: the short `/PRJ-1` form when the project has a
 *  task prefix, otherwise the canonical project/task URL. */
export function taskShareUrl(
	task: { id: string; project_id?: string; task_number: number },
	taskIdPrefix: string | undefined,
	projectId?: string,
): string {
	const origin = window.location.origin;
	if (taskIdPrefix && task.task_number > 0) {
		return `${origin}/${taskIdPrefix.toUpperCase()}-${task.task_number}`;
	}
	return `${origin}/projects/${projectId ?? task.project_id}/tasks/${task.id}`;
}

export async function getTaskByKey(taskKey: string): Promise<Task> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Task>>(
		`/tasks/by-key/${encodeURIComponent(taskKey.trim().toUpperCase())}`,
	);
	return data.data;
}

export async function updateTask(
	projectId: string,
	taskId: string,
	payload: Partial<{
		title: string;
		status_id: string | null;
		sprint_id: string | null;
		task_type_id: string | null;
		assignee_ids: string[];
		reporter_id: string | null;
		parent_task_id: string | null;
		description: unknown[] | null;
		importance: number;
		story_points?: number | null;
		start_date: string | null;
		due_date: string | null;
		tags: string[];
		custom_fields: Record<string, unknown>;
		assignment_mode: "manual" | "auto";
	}>,
): Promise<Task> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Task>>(
		`/projects/${projectId}/tasks/${taskId}`,
		payload,
	);
	return data.data;
}

export async function deleteTask(
	projectId: string,
	taskId: string,
): Promise<void> {
	await apiClient.instance.delete(`/projects/${projectId}/tasks/${taskId}`);
}

/** How many tasks one bulk request may name (the API's limit). */
export const MAX_BULK_TASKS = 500;

/** One change applied to every task of a bulk update. `assignee_ids`
 *  replaces each task's assignees; `add_assignee_ids` adds to them. */
export type BulkTaskChanges = Partial<{
	status_id: string | null;
	sprint_id: string | null;
	task_type_id: string | null;
	parent_task_id: string | null;
	importance: number;
	story_points: number | null;
	assignee_ids: string[];
	add_assignee_ids: string[];
	custom_fields: Record<string, unknown>;
	start_date: string | null;
	due_date: string | null;
}>;

/** A task a bulk request did not change, with the error a single request
 *  for it would have answered. */
export interface BulkTaskFailure {
	task_id: string;
	error_code: string;
	error: string;
	error_details?: Record<string, string>;
}

export interface BulkUpdateResult {
	updated: Task[];
	failed: BulkTaskFailure[];
}

export interface BulkDeleteResult {
	deleted: string[];
	failed: BulkTaskFailure[];
}

export async function bulkUpdateTasks(
	projectId: string,
	taskIds: string[],
	changes: BulkTaskChanges,
): Promise<BulkUpdateResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<BulkUpdateResult>
	>(`/projects/${projectId}/tasks/bulk-update`, {
		task_ids: taskIds,
		...changes,
	});
	return data.data;
}

export async function bulkDeleteTasks(
	projectId: string,
	taskIds: string[],
): Promise<BulkDeleteResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<BulkDeleteResult>
	>(`/projects/${projectId}/tasks/bulk-delete`, { task_ids: taskIds });
	return data.data;
}

export const SUBTASKS_PAGE_SIZE = 50;

export async function listSubtasks(
	projectId: string,
	parentTaskId: string,
	opts: { cursor?: string; pageSize?: number } = {},
): Promise<TaskListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskListResult>
	>(`/projects/${projectId}/tasks`, {
		params: {
			parent_task_id: parentTaskId,
			cursor: opts.cursor,
			page_size: opts.pageSize ?? SUBTASKS_PAGE_SIZE,
			include: TASK_INCLUDE,
		},
	});
	seedTaskPeople(data.data.items);
	return data.data;
}

export async function listViewTaskPositions(
	projectId: string,
	viewId: string,
): Promise<TaskPosition[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskPositionListResult>
	>(`/projects/${projectId}/views/${viewId}/task-positions`);
	return data.data.items;
}

// ── Query Options ─────────────────────────────────────────────────────────────

export const taskQueryOptions = (projectId: string, taskId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "tasks", taskId],
		queryFn: () => getTask(projectId, taskId),
		staleTime: 15_000,
	});

export const taskByKeyQueryOptions = (taskKey: string) =>
	queryOptions({
		queryKey: ["tasks", "by-key", taskKey.trim().toUpperCase()],
		queryFn: () => getTaskByKey(taskKey),
		staleTime: 15_000,
		retry: false,
	});

/** Infinite-query version of the subtasks fetch — backs the task detail
 *  panel's Subtasks section. Pages load SUBTASKS_PAGE_SIZE at a time via
 *  next_cursor, same pattern as epicTasksInfiniteQueryOptions, so a task
 *  with more than one page of direct children stays fully reachable behind
 *  a "load more" affordance instead of silently truncating. */
export const subtasksInfiniteQueryOptions = (
	projectId: string,
	parentTaskId: string,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "tasks", parentTaskId, "subtasks"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listSubtasks(projectId, parentTaskId, { cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 15_000,
	});

/** Filters that carry over from a view to the children listed under a parent
 *  row: everything except what scopes the top level (sprint, task type) or
 *  only makes sense for it (positions, sums, paging). */
export type ChildTaskFilters = Omit<
	ListTasksOptions,
	| "parentTaskId"
	| "excludeSubtasks"
	| "pageSize"
	| "cursor"
	| "sumField"
	| "viewId"
	| "sprintId"
	| "sprintIds"
	| "taskTypeIds"
	| "taskTypeNull"
>;

/** Infinite query of one parent's direct children for the nested list rows.
 *  Unlike the detail panel's subtasks query, it applies the view's filters
 *  and sort. Keyed under ["projects", id, "tasks"] so task mutations and
 *  realtime events refetch it. */
export const childTasksInfiniteQueryOptions = (
	projectId: string,
	parentTaskId: string,
	filters: ChildTaskFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: [
			"projects",
			projectId,
			"tasks",
			parentTaskId,
			"children",
			filters,
		],
		queryFn: async ({ pageParam }: { pageParam: string | undefined }) => {
			const { data } = await apiClient.instance.get<
				SuccessEnvelope<TaskListResult>
			>(`/projects/${projectId}/tasks`, {
				params: buildTaskQueryParams({
					...filters,
					parentTaskId,
					cursor: pageParam,
					pageSize: SUBTASKS_PAGE_SIZE,
				}),
			});
			seedTaskPeople(data.data.items);
			return data.data;
		},
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 15_000,
	});

/** Cursor-paged sprint list, optionally filtered by status / name search.
 *  Keyed under ["projects", id, "sprints"] so sprint mutations and realtime
 *  events refetch it. */
export const sprintsInfiniteQueryOptions = (
	projectId: string,
	filters: Pick<ListSprintsOptions, "status" | "search" | "sort"> = {},
) =>
	infiniteQueryOptions({
		queryKey: [
			"projects",
			projectId,
			"sprints",
			"list",
			{
				status: filters.status ?? null,
				search: filters.search ?? "",
				sort: filters.sort ?? "name",
			},
		] as const,
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listSprints(projectId, { ...filters, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 30_000,
	});

export const sprintQueryOptions = (projectId: string, sprintId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "sprints", sprintId],
		queryFn: () => getSprint(projectId, sprintId),
		staleTime: 30_000,
	});

export const allTasksQueryOptions = (
	projectId: string,
	opts: ListTasksOptions = {},
) =>
	queryOptions({
		queryKey: ["projects", projectId, "tasks", opts],
		queryFn: () => listAllTasks(projectId, opts),
		staleTime: 15_000,
	});

export const viewTaskPositionsQueryOptions = (
	projectId: string,
	viewId: string,
) =>
	queryOptions({
		queryKey: ["projects", projectId, "views", viewId, "task-positions"],
		queryFn: () => listViewTaskPositions(projectId, viewId),
		staleTime: 15_000,
	});

/** Count of a sprint's tasks, optionally restricted to the given statuses,
 *  from the count endpoint (no task rows are loaded). */
export const sprintTaskCountQueryOptions = (
	projectId: string,
	sprintId: string,
	statusIds?: string[],
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"sprints",
			sprintId,
			"tasks",
			"count",
			statusIds ?? null,
		],
		queryFn: () => countTasks(projectId, { sprintId, statusIds }),
		staleTime: 15_000,
	});

export const EPIC_TASKS_PAGE_SIZE = 20;

/** Fetches one page of tasks whose task_type is "Epic" for a project.
 *  Cursor-paginated at EPIC_TASKS_PAGE_SIZE (well under the backend's 200
 *  max page size) — callers that need every epic should page through with
 *  epicTasksInfiniteQueryOptions rather than requesting one giant page. */
export async function listEpicTasks(
	projectId: string,
	epicTypeId: string,
	opts: { cursor?: string } = {},
): Promise<TaskListResult> {
	return listAllTasks(projectId, {
		taskTypeIds: [epicTypeId],
		pageSize: EPIC_TASKS_PAGE_SIZE,
		cursor: opts.cursor,
	});
}

/** Infinite-query version of the epic-task fetch — backs every epic picker
 *  (task detail Epic field, board/list-view quick-pick popovers, the
 *  right-click "Epic" submenu). Pages load 20 at a time via next_cursor;
 *  consumers flatten `data.pages` into a flat epic list and expose
 *  fetchNextPage/hasNextPage as "Load more" affordances in the picker UI. */
export const epicTasksInfiniteQueryOptions = (
	projectId: string,
	epicTypeId: string,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "tasks", "epics", epicTypeId],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listEpicTasks(projectId, epicTypeId, { cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 30_000,
		enabled: !!projectId && !!epicTypeId,
	});

/** Cursor-paginated search backing the epic picker's search box — queried
 *  directly (outside the shared useInfiniteQuery above) against the same
 *  `search` param used elsewhere for task lookup, since a project can have
 *  far more epics than the picker keeps paginated locally and filtering
 *  only the loaded page would silently miss most of them. Callers debounce
 *  input before calling this, and page through matches the same way
 *  listEpicTasks does. */
export async function searchEpicTasks(
	projectId: string,
	epicTypeId: string,
	query: string,
	opts: { cursor?: string } = {},
): Promise<TaskListResult> {
	return listAllTasks(projectId, {
		taskTypeIds: [epicTypeId],
		search: query,
		pageSize: EPIC_TASKS_PAGE_SIZE,
		cursor: opts.cursor,
	});
}

export const TASK_PICKER_PAGE_SIZE = 20;

/** Fetches one page of any task in the project (no type filter) — backs
 *  generic "pick a task" pickers (e.g. an automation trigger's fixed target
 *  task), same shape and page size as listEpicTasks minus the type filter. */
export async function listTasksForPicker(
	projectId: string,
	opts: { cursor?: string } = {},
): Promise<TaskListResult> {
	return listAllTasks(projectId, {
		pageSize: TASK_PICKER_PAGE_SIZE,
		cursor: opts.cursor,
	});
}

/** Infinite-query version of listTasksForPicker — mirrors
 *  epicTasksInfiniteQueryOptions for pickers that choose from any task
 *  rather than epics only. */
export const tasksPickerInfiniteQueryOptions = (projectId: string) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "tasks", "picker"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listTasksForPicker(projectId, { cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 30_000,
		enabled: !!projectId,
	});

/** Cursor-paginated search backing a generic task picker's search box — same
 *  shape as searchEpicTasks minus the epic type filter. */
export async function searchTasksForPicker(
	projectId: string,
	query: string,
	opts: { cursor?: string } = {},
): Promise<TaskListResult> {
	return listAllTasks(projectId, {
		search: query,
		pageSize: TASK_PICKER_PAGE_SIZE,
		cursor: opts.cursor,
	});
}

// ── Activity & Comments API ────────────────────────────────────────────────────

export interface Activity {
	id: string;
	task_id: string;
	actor_id?: string | null;
	actor_name: string;
	actor_username: string;
	actor_avatar_url?: string | null;
	actor_avatar_thumb_url?: string | null;
	activity_type: string;
	content: Record<string, unknown> | unknown[];
	created_at: string;
	updated_at: string;
}

export const ACTIVITY_PAGE_SIZE = 30;

/** One page of a task's activity, newest first; pass the previous page's
 *  next_cursor to get the next, older page. */
export async function listTaskActivities(
	projectId: string,
	taskId: string,
	cursor?: string,
): Promise<{ items: Activity[]; next_cursor?: string | null }> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: Activity[]; next_cursor?: string | null }>
	>(`/projects/${projectId}/tasks/${taskId}/activities`, {
		params: {
			page_size: ACTIVITY_PAGE_SIZE,
			...(cursor ? { cursor } : {}),
		},
	});
	return data.data;
}

export async function addComment(
	projectId: string,
	taskId: string,
	content: unknown[],
): Promise<Activity> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Activity>>(
		`/projects/${projectId}/tasks/${taskId}/activities/comments`,
		{ content },
	);
	return data.data;
}

export async function updateComment(
	projectId: string,
	taskId: string,
	commentId: string,
	content: unknown[],
): Promise<Activity> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Activity>>(
		`/projects/${projectId}/tasks/${taskId}/activities/comments/${commentId}`,
		{ content },
	);
	return data.data;
}

export async function deleteComment(
	projectId: string,
	taskId: string,
	commentId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/tasks/${taskId}/activities/comments/${commentId}`,
	);
}

// ── Task Links ────────────────────────────────────────────────────────────────

export type LinkType = "blocks" | "relates_to" | "duplicates";

export type DisplayLinkType =
	| "blocks"
	| "is_blocked_by"
	| "relates_to"
	| "duplicates"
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

export const TASK_LINKS_PAGE_SIZE = 30;

/** One page of a task's links; `total_count` covers all of them. */
export interface TaskLinkPage {
	items: TaskLink[];
	page_size: number;
	next_cursor: string | null;
	total_count: number;
}

export async function listTaskLinks(
	projectId: string,
	taskId: string,
	cursor?: string,
): Promise<TaskLinkPage> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<TaskLinkPage>>(
		`/projects/${projectId}/tasks/${taskId}/links`,
		{ params: { page_size: TASK_LINKS_PAGE_SIZE, cursor } },
	);
	return data.data;
}

export async function createTaskLink(
	projectId: string,
	taskId: string,
	payload: { target_task_id: string; link_type: LinkType },
): Promise<TaskLink> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<TaskLink>>(
		`/projects/${projectId}/tasks/${taskId}/links`,
		payload,
	);
	return data.data;
}

export async function deleteTaskLink(
	projectId: string,
	taskId: string,
	linkId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/tasks/${taskId}/links/${linkId}`,
	);
}

/** A link in a project-wide listing: just the two task ids, no summary. */
export interface ProjectTaskLink {
	id: string;
	source_task_id: string;
	target_task_id: string;
	link_type: LinkType;
	created_at: string;
}

export const PROJECT_TASK_LINKS_PAGE_SIZE = 500;
/** Stops a runaway listing: 20 pages of 500 is far more links of one type
 *  than a project's chart can show. */
const PROJECT_TASK_LINKS_MAX_PAGES = 20;

/** Every link of `linkType` in the project between tasks the caller may read,
 *  oldest first, gathered across pages. */
export async function listProjectTaskLinks(
	projectId: string,
	linkType: LinkType,
): Promise<ProjectTaskLink[]> {
	const links: ProjectTaskLink[] = [];
	let cursor: string | undefined;
	for (let page = 0; page < PROJECT_TASK_LINKS_MAX_PAGES; page++) {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<{
				items: ProjectTaskLink[];
				next_cursor: string | null;
			}>
		>(`/projects/${projectId}/task-links`, {
			params: {
				link_type: linkType,
				page_size: PROJECT_TASK_LINKS_PAGE_SIZE,
				cursor,
			},
		});
		links.push(...data.data.items);
		if (!data.data.next_cursor) break;
		cursor = data.data.next_cursor;
	}
	return links;
}

/** Key prefix of the project-wide link listings; a link change refreshes them. */
export const projectTaskLinksKey = (projectId: string) =>
	["projects", projectId, "task-links"] as const;

export const projectTaskLinksQueryOptions = (
	projectId: string,
	linkType: LinkType,
) =>
	queryOptions({
		queryKey: [...projectTaskLinksKey(projectId), linkType],
		queryFn: () => listProjectTaskLinks(projectId, linkType),
		staleTime: 15_000,
		enabled: !!projectId,
	});

export const taskLinksQueryOptions = (projectId: string, taskId: string) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "tasks", taskId, "links"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listTaskLinks(projectId, taskId, pageParam),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		staleTime: 15_000,
		enabled: !!projectId && !!taskId,
	});
