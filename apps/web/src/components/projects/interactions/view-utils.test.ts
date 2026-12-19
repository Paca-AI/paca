// Regression tests for the "load more" pagination / task-detail-modal fixes
// in interaction-layout.tsx (see the fix's commit for the full root-cause
// write-up). These exercise the extracted pure logic directly rather than
// mounting the full InteractionLayout component, which requires a large
// amount of router/query/plugin-registry context.

import { describe, expect, it } from "vitest";
import type {
	ListTasksOptions,
	Task,
	TaskListResult,
} from "@/lib/interaction-api";
import type { TaskStatus } from "@/lib/project-api";
import {
	areColumnQueriesLoading,
	buildDynamicGroupDefs,
	defaultCreateStatusId,
	getColumnGroupDefs,
	getSwimlaneDefs,
	getTaskColumnKeys,
	hasApiColumns,
	inSprintScope,
	isAutoAssignPending,
	keepPreviousDataOnPageSizeChangeOnly,
	resolveCustomFieldFilters,
	resolveSelectedTask,
	shouldClearColumnExtras,
} from "./view-utils";

const PROJECT_ID = "proj-1";

const makeTask = (overrides: Partial<Task> = {}): Task => ({
	id: "task-1",
	project_id: PROJECT_ID,
	title: "Do the thing",
	task_number: 0,
	sprint_id: null,
	status_id: "status-todo",
	task_type_id: null,
	parent_task_id: null,
	description: null,
	importance: 0,
	assignee_ids: [],
	reporter_id: null,
	custom_fields: {},
	view_position: null,
	view_group_key: null,
	created_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
	assignment_mode: "manual",
	...overrides,
});

const makeResult = (
	overrides: Partial<TaskListResult> = {},
): TaskListResult => ({
	items: [],
	page_size: 20,
	next_cursor: null,
	...overrides,
});

describe("inSprintScope", () => {
	const inA = { sprint_id: "a" };
	const inBacklog = { sprint_id: null };

	it("drops a task moved out of the sprint being viewed", () => {
		expect(inSprintScope(inA, { sprintId: "a" })).toBe(true);
		expect(inSprintScope({ sprint_id: "b" }, { sprintId: "a" })).toBe(false);
		expect(inSprintScope(inBacklog, { sprintId: "a" })).toBe(false);
	});

	it("keeps only unscheduled tasks in the backlog", () => {
		expect(inSprintScope(inBacklog, { sprintId: null })).toBe(true);
		expect(inSprintScope(inA, { sprintId: null })).toBe(false);
	});

	it("lets a list of sprints win over the single sprint, as the API does", () => {
		const scope = { sprintId: null, sprintIds: ["a"] };
		expect(inSprintScope(inA, scope)).toBe(true);
		expect(inSprintScope(inBacklog, scope)).toBe(false);
	});

	it("matches ids from a link written in capitals", () => {
		expect(inSprintScope(inA, { sprintId: "A" })).toBe(true);
		expect(inSprintScope(inA, { sprintIds: ["A"] })).toBe(true);
	});

	it("keeps everything when the view is not scoped to a sprint", () => {
		expect(inSprintScope(inA, {})).toBe(true);
		expect(inSprintScope(inBacklog, { sprintIds: [] })).toBe(true);
	});
});

describe("shouldClearColumnExtras", () => {
	it("does not clear while the base query has no data yet", () => {
		expect(shouldClearColumnExtras(undefined, 35)).toBe(false);
	});

	it("does not clear while the base query hasn't caught up and more pages remain", () => {
		const data = makeResult({
			items: [makeTask(), makeTask({ id: "task-2" })],
			next_cursor: "cursor-1",
		});
		expect(shouldClearColumnExtras(data, 35)).toBe(false);
	});

	it("clears once the base query has reached the expected depth", () => {
		const items = Array.from({ length: 35 }, (_, i) =>
			makeTask({ id: `task-${i}` }),
		);
		const data = makeResult({ items, next_cursor: "cursor-more" });
		expect(shouldClearColumnExtras(data, 35)).toBe(true);
	});

	it("clears when the base query is exhausted even if shorter than expected depth (regression: deleted/moved task)", () => {
		// A column expanded to depth 35 via "load more", then one of those
		// tasks got deleted (or moved out of the column) by someone else —
		// the true total is now 34, which the base query can never re-reach.
		// The base query reporting `next_cursor: null` (nothing left to
		// fetch) must be treated as authoritative so extras don't linger
		// forever holding the deleted/moved task.
		const items = Array.from({ length: 34 }, (_, i) =>
			makeTask({ id: `task-${i}` }),
		);
		const data = makeResult({ items, next_cursor: null });
		expect(shouldClearColumnExtras(data, 35)).toBe(true);
	});

	it("treats an undefined next_cursor the same as null (exhausted)", () => {
		const items = [makeTask()];
		const data: Pick<TaskListResult, "items" | "next_cursor"> = { items };
		expect(shouldClearColumnExtras(data, 35)).toBe(true);
	});
});

describe("resolveSelectedTask", () => {
	it("resolves to null and clears the cache when nothing is selected", () => {
		const cached = makeTask({ id: "task-cached" });
		expect(resolveSelectedTask([], null, cached)).toEqual({
			resolved: null,
			nextLastKnown: null,
		});
	});

	it("resolves the task straight from the list and caches it when present", () => {
		const task = makeTask({ id: "task-1", title: "Fresh title" });
		const result = resolveSelectedTask([task], "task-1", null);
		expect(result.resolved).toBe(task);
		expect(result.nextLastKnown).toBe(task);
	});

	it("falls back to the cached task when the selection transiently drops out of the list (regression: modal flash-close)", () => {
		// Simulates the reported bug: the task detail dialog is open for
		// "task-1", a background refetch (triggered by the dialog itself
		// re-observing sprints/customFields) briefly empties `tasks` before
		// the expanded page re-resolves.
		const cached = makeTask({ id: "task-1", title: "Cached title" });
		const result = resolveSelectedTask([], "task-1", cached);
		expect(result.resolved).toBe(cached);
		// Untouched — still available if the next lookup is also a miss.
		expect(result.nextLastKnown).toBe(cached);
	});

	it("does not fall back to a cached task belonging to a different id", () => {
		const cached = makeTask({ id: "task-other" });
		const result = resolveSelectedTask([], "task-1", cached);
		expect(result.resolved).toBeNull();
		// The stale cache for the other id is left untouched rather than
		// wiped, so it can still resolve if that id is re-selected later.
		expect(result.nextLastKnown).toBe(cached);
	});

	it("prefers a freshly-found task over the cached one for the same id", () => {
		const cached = makeTask({ id: "task-1", title: "Stale title" });
		const fresh = makeTask({ id: "task-1", title: "Fresh title" });
		const result = resolveSelectedTask([fresh], "task-1", cached);
		expect(result.resolved).toBe(fresh);
		expect(result.nextLastKnown).toBe(fresh);
	});
});

describe("keepPreviousDataOnPageSizeChangeOnly", () => {
	const prevData = makeResult({ items: [makeTask()] });

	it("returns undefined when there is no previous query (first-ever fetch)", () => {
		const placeholderFn = keepPreviousDataOnPageSizeChangeOnly({
			pageSize: 20,
		});
		expect(placeholderFn(undefined, undefined)).toBeUndefined();
	});

	it("returns undefined when the previous query never resolved (no data to reuse)", () => {
		const placeholderFn = keepPreviousDataOnPageSizeChangeOnly({
			pageSize: 20,
		});
		const previousQuery = { queryKey: ["col", { pageSize: 5 }] as const };
		expect(placeholderFn(undefined, previousQuery)).toBeUndefined();
	});

	it("keeps the previous page's data when only pageSize changed (regression: 'load more')", () => {
		const opts: ListTasksOptions = { statusIds: ["status-todo"], pageSize: 5 };
		const grownOpts: ListTasksOptions = { ...opts, pageSize: 20 };
		const placeholderFn = keepPreviousDataOnPageSizeChangeOnly(grownOpts);
		const previousQuery = { queryKey: ["col", opts] as const };
		expect(placeholderFn(prevData, previousQuery)).toBe(prevData);
	});

	it("drops previous data when a filter changed alongside pageSize (regression: stale filter results)", () => {
		// Reported issue: because these queries key on the full options object,
		// blindly reusing previous data across *any* key change (the stock
		// `keepPreviousData` helper) would keep showing a stale, non-matching
		// result set when a user changes a filter — with no loading indicator.
		const opts: ListTasksOptions = { statusIds: ["status-todo"], pageSize: 5 };
		const filterChanged: ListTasksOptions = {
			statusIds: ["status-done"],
			pageSize: 5,
		};
		const placeholderFn = keepPreviousDataOnPageSizeChangeOnly(filterChanged);
		const previousQuery = { queryKey: ["col", opts] as const };
		expect(placeholderFn(prevData, previousQuery)).toBeUndefined();
	});

	it("drops previous data when the search term changed", () => {
		const opts: ListTasksOptions = { search: "foo", pageSize: 5 };
		const searchChanged: ListTasksOptions = { search: "bar", pageSize: 5 };
		const placeholderFn = keepPreviousDataOnPageSizeChangeOnly(searchChanged);
		const previousQuery = { queryKey: ["col", opts] as const };
		expect(placeholderFn(prevData, previousQuery)).toBeUndefined();
	});
});

describe("isAutoAssignPending", () => {
	it("is pending only while in auto mode with nobody assigned yet", () => {
		expect(
			isAutoAssignPending({ assignment_mode: "auto", assignee_ids: [] }),
		).toBe(true);
		expect(isAutoAssignPending({ assignment_mode: "auto" })).toBe(true);
	});

	// Regression: the server keeps assignment_mode "auto" after Jev picks
	// someone, which used to keep showing "Auto" instead of that assignee.
	it("is not pending once Auto has assigned someone", () => {
		expect(
			isAutoAssignPending({ assignment_mode: "auto", assignee_ids: ["m-1"] }),
		).toBe(false);
	});

	it("is never pending in manual mode", () => {
		expect(
			isAutoAssignPending({ assignment_mode: "manual", assignee_ids: [] }),
		).toBe(false);
	});
});

describe("grouping by tags", () => {
	const ctx = { statuses: [], taskTypes: [], members: [], customFields: [] };
	const t = ((k: string) => k) as never;

	it("puts a multi-tag task in every tag group and untagged tasks in __none", () => {
		expect(
			getTaskColumnKeys(makeTask({ tags: ["a", "b"] }), "tags", ctx),
		).toEqual(["a", "b"]);
		expect(getTaskColumnKeys(makeTask({ tags: [] }), "tags", ctx)).toEqual([
			"__none",
		]);
		expect(getTaskColumnKeys(makeTask(), "tags", ctx)).toEqual(["__none"]);
	});

	it("builds dynamic groups from loaded tags plus a trailing None group", () => {
		const defs = buildDynamicGroupDefs(
			[makeTask({ tags: ["a", "b"] }), makeTask({ id: "t2", tags: ["b"] })],
			"tags",
			ctx,
			t,
		);
		expect(defs.map((d) => d.key)).toEqual(["a", "b", "__none"]);
	});
});

describe("grouping by project", () => {
	const ctx = (projects?: { id: string; name: string }[]) => ({
		statuses: [],
		members: [],
		taskTypes: [],
		customFields: [{ field_key: "project" } as never],
		projects,
	});
	const task = makeTask({ custom_fields: { project: "apollo" } });

	it("uses a custom field keyed project when no projects are given", () => {
		expect(getTaskColumnKeys(task, "project", ctx())).toEqual(["apollo"]);
	});

	it("uses the task's project when the view spans several", () => {
		expect(
			getTaskColumnKeys(task, "project", ctx([{ id: PROJECT_ID, name: "A" }])),
		).toEqual([PROJECT_ID]);
	});
});

describe("API-listed columns", () => {
	const t = ((k: string) => k) as never;
	const ctx = { statuses: [], taskTypes: [], members: [], customFields: [] };

	it("uses the columns the API listed, plus a None column", () => {
		const defs = getColumnGroupDefs(
			"tags",
			{ ...ctx, dynamicColumns: [{ key: "a", label: "a" }] },
			t,
		);
		expect(defs.map((d) => d.key)).toEqual(["a", "__none"]);
		const people = getColumnGroupDefs(
			"assignee",
			{ ...ctx, dynamicColumns: [{ key: "m1", label: "Mia" }] },
			t,
		);
		expect(people.map((d) => d.label)).toEqual([
			"Mia",
			"viewUtils.groups.unassigned",
		]);
	});

	it("has no tags columns until the API has listed them", () => {
		expect(getColumnGroupDefs("tags", ctx, t)).toEqual([]);
	});

	it("builds swimlanes without the view's API-listed columns", () => {
		const defs = getSwimlaneDefs(
			"assignee",
			{
				...ctx,
				members: [{ id: "m1", username: "mia", full_name: "Mia" } as never],
				dynamicColumns: [{ key: "some-tag", label: "some-tag" }],
			},
			t,
		);
		expect(defs.map((d) => d.key)).toEqual(["m1", "__unassigned"]);
	});

	it("knows which column_bys the API lists the columns of", () => {
		expect(hasApiColumns("tags", [])).toBe(true);
		expect(hasApiColumns("assignee", [])).toBe(true);
		expect(hasApiColumns("reporter", [])).toBe(true);
		expect(hasApiColumns("status", [])).toBe(false);
		expect(hasApiColumns("importance", [])).toBe(false);
	});

	it("puts a multi-assignee task in every assignee's column", () => {
		expect(
			getTaskColumnKeys(
				makeTask({ assignee_ids: ["a", "b"] }),
				"assignee",
				ctx,
			),
		).toEqual(["a", "b"]);
		expect(getTaskColumnKeys(makeTask(), "assignee", ctx)).toEqual([
			"__unassigned",
		]);
	});

	it("treats an unset checkbox as No", () => {
		const cf = [
			{ field_key: "done", field_type: "boolean", options: [] },
		] as never;
		expect(
			getTaskColumnKeys(makeTask({ custom_fields: {} }), "done", {
				...ctx,
				customFields: cf,
			}),
		).toEqual(["false"]);
	});
});

describe("defaultCreateStatusId", () => {
	const status = (
		id: string,
		category: string,
		position: number,
		is_default = false,
	) =>
		({
			id,
			project_id: PROJECT_ID,
			name: id,
			color: "#000",
			position,
			category,
			is_default,
		}) as unknown as TaskStatus;

	it("prefers the project's default status over an earlier open one", () => {
		const statuses = [
			status("refinement", "refinement", 1),
			status("backlog", "backlog", 2, true),
			status("done", "done", 5),
		];
		expect(defaultCreateStatusId(statuses)).toBe("backlog");
	});

	it("falls back to the first non-done status when none is default", () => {
		expect(
			defaultCreateStatusId([
				status("done", "done", 1),
				status("todo", "todo", 2),
			]),
		).toBe("todo");
	});

	it("returns an empty string for no statuses", () => {
		expect(defaultCreateStatusId([])).toBe("");
	});
});

describe("areColumnQueriesLoading", () => {
	const loaded = { data: makeResult(), fetchStatus: "idle" };
	const fetching = { data: undefined, fetchStatus: "fetching" };
	const idleEmpty = { data: undefined, fetchStatus: "idle" };

	it("returns true during the initial load while any column is still fetching", () => {
		expect(areColumnQueriesLoading([loaded, fetching], false)).toBe(true);
		expect(areColumnQueriesLoading([fetching, fetching], false)).toBe(true);
	});

	it("returns false once all columns have resolved or are idle", () => {
		expect(areColumnQueriesLoading([loaded, loaded], false)).toBe(false);
		expect(areColumnQueriesLoading([idleEmpty], false)).toBe(false);
	});

	it("keeps the board mounted when a new column starts fetching after the scope has loaded (regression: #642)", () => {
		// Editing a task (e.g. adding a new tag/assignee/custom-field value) or
		// loading more sprint columns adds a new column query while existing
		// columns already hold data. Unmounting BoardView for a skeleton here
		// resets horizontal and vertical scroll position back to top-left.
		expect(areColumnQueriesLoading([loaded, loaded, fetching], true)).toBe(
			false,
		);
	});

	it("still shows the skeleton if every column loses its data (e.g. cache reset)", () => {
		expect(areColumnQueriesLoading([fetching, fetching], true)).toBe(true);
	});
});

describe("resolveCustomFieldFilters", () => {
	const def = (
		field_key: string,
		field_type: string,
		options: { value: string }[] = [],
	) => ({ field_key, field_type, options }) as never;
	const fields = [
		def("team", "select", [{ value: "core" }, { value: "web" }]),
		def("shipped", "boolean"),
		def("budget", "number"),
		def("review", "date"),
		def("note", "text"),
	];

	it("turns a selector into its values, whatever the field type", () => {
		expect(
			resolveCustomFieldFilters(
				{
					team: { selector: { all: false, items: { core: true } } },
					shipped: { selector: { all: false, items: { true: true } } },
				},
				fields,
			),
		).toEqual({ team: { values: ["core"] }, shipped: { values: ["true"] } });
	});

	it("keeps ranges and text as they are", () => {
		expect(
			resolveCustomFieldFilters(
				{
					budget: { min: 5 },
					review: { before: "2026-01-01" },
					note: { contains: "x" },
				},
				fields,
			),
		).toEqual({
			budget: { min: 5, max: undefined },
			review: { after: undefined, before: "2026-01-01" },
			note: { contains: "x" },
		});
	});

	it("leaves out empty filters and fields that no longer exist", () => {
		expect(
			resolveCustomFieldFilters(
				{ team: {}, budget: {}, gone: { contains: "x" } },
				fields,
			),
		).toBeUndefined();
		expect(resolveCustomFieldFilters(undefined, fields)).toBeUndefined();
	});
});
