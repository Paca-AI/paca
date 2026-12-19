// Patches the React Query cache from a change instead of refetching.
//
// A change delivered by the sync protocol may carry the entity as it is after
// the change (see events.Event.Snapshot in the API). Where it does, the cache
// is updated in place and only what the entity cannot answer is refetched:
//
//   - the entity's own query and every cached list that already contains it
//     are updated in place, so a card or a row changes at once;
//   - a list is refetched only when the change could move the entity in or out
//     of it (a field a list can filter or group on changed, or the entity was
//     created or deleted). Lists are filtered on the server, so the client
//     cannot tell on its own.
//
// A change without a snapshot (an automation, a worker, an older server) is
// "unhandled": the caller falls back to invalidating, as before.

import type { Query, QueryClient, QueryKey } from "@tanstack/react-query";
import { isOwnOp } from "./client-ops";
import type { Task, TaskViewCell, TaskViewResult } from "./interaction-api";
import type { RealtimeEvent } from "./socket-client";

export type PatchResult = "patched" | "unhandled";

// The fields of a task update that a list can filter, group or sort on, so
// the task may now belong elsewhere in it, or to another list altogether.
// Names are those of the API's task.updated diff. Only a title (or an edit
// that records no field) leaves every list as it was.
const TASK_MEMBERSHIP_FIELDS = new Set([
	"importance",
	"story_points",
	"start_date",
	"due_date",
	"status",
	"task_type",
	"sprint",
	"parent",
	"parent_task",
	"assignee",
	"assignment_mode",
	"reporter",
	"tags",
	"custom_fields",
]);

const UUID_RE =
	/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// A query that holds lists of tasks (or counts of them): task lists keyed by
// their options, the per-column lists and the column definitions of a board,
// epics, pickers, a parent's subtasks and children, a sprint's tasks and their
// counts, and the signed-in user's assigned tasks.
//
// Under ["projects", p, "tasks"] a key is a single task's own (a uuid) or
// something that hangs off it (links, attachments, its timeline) unless it is
// a parent's subtasks/children; anything else there (an options object or a
// word such as "col", "columns", "epics", "picker") is a list. Deciding by
// what a task's own key looks like, rather than by listing the words, keeps a
// list added later from being missed.
export function isTaskListKey(key: QueryKey, projectId: string): boolean {
	if (key[0] === "users" && key[1] === "me" && key[2] === "tasks") return true;
	if (key[0] !== "projects" || key[1] !== projectId) return false;
	if (key[2] === "sprints") return key[4] === "tasks";
	if (key[2] !== "tasks") return false;
	const third = key[3];
	if (third === undefined || third === null) return false;
	if (typeof third === "string" && UUID_RE.test(third)) {
		return key[4] === "subtasks" || key[4] === "children";
	}
	return true;
}

function changedFields(payload: Record<string, unknown>): string[] | null {
	const content = payload.content;
	if (typeof content !== "string") return null;
	try {
		const parsed = JSON.parse(content) as {
			changes?: Array<{ field?: unknown }>;
		};
		if (!Array.isArray(parsed.changes)) return null;
		return parsed.changes.flatMap((c) =>
			typeof c.field === "string" ? [c.field] : [],
		);
	} catch {
		return null;
	}
}

// What the snapshot may overwrite: everything but the description (the
// snapshot omits it; collaborative editing owns it) and the embedded people
// (lists embed them, a snapshot does not).
function mergeTask(
	existing: Record<string, unknown>,
	snapshot: Record<string, unknown>,
): Record<string, unknown> {
	const { description: _d, assignees: _a, reporter: _r, ...fields } = snapshot;
	const next = { ...existing, ...fields };
	// The embedded people follow their ids: drop them when the ids changed.
	if (
		JSON.stringify(existing.assignee_ids) !==
		JSON.stringify(fields.assignee_ids)
	) {
		delete next.assignees;
	}
	if (existing.reporter_id !== fields.reporter_id) delete next.reporter;
	return next;
}

// A snapshot older than, or as old as, the copy a cache holds changes nothing:
// it is a repeat (a replay overlapping live delivery, the echo of the client's
// own mutation whose response already wrote it) or arrived out of order.
// Versions are the row version the database bumps on every update; a snapshot
// or a copy without one is never called stale, so nothing is dropped by guess.
export function isStaleSnapshot(
	existing: Record<string, unknown>,
	snapshot: Record<string, unknown>,
): boolean {
	const have = existing.version;
	const got = snapshot.version;
	return typeof have === "number" && typeof got === "number" && got <= have;
}

function isRecord(v: unknown): v is Record<string, unknown> {
	return !!v && typeof v === "object" && !Array.isArray(v);
}

// mapRows rewrites every row (an object with a string id) of a cached list value (a result with
// items, an infinite query's pages, or a bare array) with `fn`, returning the
// same object when nothing changed so React Query keeps the reference.
function mapRows(
	data: unknown,
	fn: (task: Record<string, unknown>) => Record<string, unknown> | null,
): unknown {
	const mapList = (items: unknown[]): unknown[] => {
		let changed = false;
		const out: unknown[] = [];
		for (const item of items) {
			if (!isRecord(item) || typeof item.id !== "string") {
				out.push(item);
				continue;
			}
			const next = fn(item);
			if (next === item) {
				out.push(item);
				continue;
			}
			changed = true;
			if (next !== null) out.push(next);
		}
		return changed ? out : items;
	};
	if (Array.isArray(data)) return mapList(data);
	if (!isRecord(data)) return data;
	if (Array.isArray(data.items)) {
		const items = mapList(data.items);
		return items === data.items ? data : { ...data, items };
	}
	// A task view: each cell is a list.
	if (Array.isArray(data.cells)) {
		let changed = false;
		const cells = data.cells.map((cell: unknown) => {
			const next = mapRows(cell, fn);
			if (next !== cell) changed = true;
			return next;
		});
		return changed ? { ...data, cells } : data;
	}
	if (Array.isArray(data.pages)) {
		let changed = false;
		const pages = data.pages.map((page: unknown) => {
			const next = mapRows(page, fn);
			if (next !== page) changed = true;
			return next;
		});
		return changed ? { ...data, pages } : data;
	}
	return data;
}

/**
 * Refetches what hangs off one task, without touching its own query or any
 * list. `segments` names which parts ("activities", "links", "attachments",
 * "subtasks", ...): a comment only changes the timeline, so refreshing the
 * rest would be requests for nothing. Omitted, all of them.
 */
export function refreshTaskSubQueries(
	queryClient: QueryClient,
	projectId: string,
	taskId: string,
	segments?: readonly string[],
): void {
	void queryClient.invalidateQueries({
		predicate: (q) =>
			q.queryKey[0] === "projects" &&
			q.queryKey[1] === projectId &&
			q.queryKey[2] === "tasks" &&
			q.queryKey[3] === taskId &&
			q.queryKey.length > 4 &&
			(segments === undefined || segments.includes(String(q.queryKey[4]))),
	});
}

// The fields of a task that another task's links show.
const LINKED_TASK_FIELDS = [
	"title",
	"status_id",
	"task_type_id",
	"importance",
	"assignee_ids",
] as const;

// Refetches the cached link lists (of other tasks) whose copy of this task is
// out of date: any copy when it was deleted. The copies carry no version, so
// they are refetched rather than patched.
function refreshLinksShowing(
	queryClient: QueryClient,
	projectId: string,
	taskId: string,
	snapshot: Record<string, unknown> | null,
	own: boolean,
): void {
	const outdated = (link: unknown) => {
		if (!isRecord(link) || !isRecord(link.linked_task)) return false;
		const copy = link.linked_task;
		if (copy.id !== taskId) return false;
		return (
			!snapshot ||
			LINKED_TASK_FIELDS.some(
				(f) =>
					JSON.stringify(copy[f] ?? null) !==
					JSON.stringify(snapshot[f] ?? null),
			)
		);
	};
	const filter = {
		predicate: (q: Query) => {
			const key = q.queryKey;
			if (key[0] !== "projects" || key[1] !== projectId) return false;
			if (key[2] !== "tasks" || key[4] !== "links") return false;
			const data = q.state.data;
			if (!isRecord(data) || !Array.isArray(data.pages)) return false;
			return data.pages.some(
				(page) =>
					isRecord(page) &&
					Array.isArray(page.items) &&
					page.items.some(outdated),
			);
		},
	};
	if (queryClient.getQueryCache().findAll(filter).length === 0) return;
	void queryClient.invalidateQueries({
		...filter,
		refetchType: own ? "none" : "active",
	});
}

/** Applies a task.created / task.updated / task.deleted change. */
export function applyTaskChange(
	queryClient: QueryClient,
	projectId: string,
	event: RealtimeEvent,
): PatchResult {
	const { change } = event;
	if (!change || change.entityType !== "task") return "unhandled";
	const taskId = change.taskId ?? change.entityId;
	if (!taskId) return "unhandled";
	const detailKey = ["projects", projectId, "tasks", taskId] as const;
	const lists = {
		predicate: (q: { queryKey: QueryKey }) =>
			isTaskListKey(q.queryKey, projectId),
	};
	// The echo of this tab's own mutation: the mutation has refreshed what it
	// shows, so the lists are only marked stale (a list opened later refetches)
	// and the active ones are not fetched a second time.
	const own = isOwnOp(change.clientOpId);
	const refetchLists = () =>
		void queryClient.invalidateQueries({
			...lists,
			refetchType: own ? "none" : "active",
		});
	if (event.type === "task.deleted") {
		queryClient.removeQueries({ queryKey: detailKey, exact: true });
		queryClient.setQueriesData(lists, (data: unknown) =>
			mapRows(data, (t) => (t.id === taskId ? null : t)),
		);
		// Totals, paging cursors and parents' subtask counts.
		refetchLists();
		refreshLinksShowing(queryClient, projectId, taskId, null, own);
		return "patched";
	}

	const entity = change.entity;
	if (!isRecord(entity) || entity.id !== taskId) return "unhandled";

	if (event.type === "task.created") {
		queryClient.setQueryData(detailKey, (old: unknown) =>
			isRecord(old) ? mergeTask(old, entity) : entity,
		);
		// A new task may belong to any list.
		refetchLists();
		return "patched";
	}

	if (event.type === "task.updated") {
		refreshLinksShowing(queryClient, projectId, taskId, entity, own);
		// Patch every cached copy that is older than the snapshot; remember
		// whether any copy was there and whether any was news to it.
		let seen = 0;
		let applied = 0;
		queryClient.setQueryData(detailKey, (old: unknown) => {
			if (!isRecord(old)) return old;
			seen++;
			if (isStaleSnapshot(old, entity)) return old;
			applied++;
			return mergeTask(old, entity);
		});
		queryClient.setQueriesData(lists, (data: unknown) =>
			mapRows(data, (t) => {
				if (t.id !== taskId) return t;
				seen++;
				if (isStaleSnapshot(t, entity)) return t;
				applied++;
				return mergeTask(t, entity);
			}),
		);
		// Every copy already as new as this change: a repeat or a stale arrival.
		// Whatever it would have refreshed was refreshed by the newer change.
		if (seen > 0 && applied === 0) return "patched";
		// An update adds an entry to the task's timeline; the rest of what hangs
		// off it (links, attachments, subtasks) is unchanged, and a changed child
		// is patched in the subtask lists above.
		refreshTaskSubQueries(queryClient, projectId, taskId, ["activities"]);
		const fields = changedFields(event.payload);
		// Unknown fields (no diff in the payload) are treated as moving the task.
		if (!fields || fields.some((f) => TASK_MEMBERSHIP_FIELDS.has(f))) {
			refetchLists();
		}
		return "patched";
	}

	return "unhandled";
}

// ── This client's own changes ────────────────────────────────────────────────
//
// A mutation's response is written into the cached lists at once, so a view
// does not wait for the refetch that follows to show what was just saved. That
// refetch still settles what only the server knows: which lists the task now
// belongs to, and their totals.

/** Rewrites rows a component holds outside the query cache ("load more"). */
export type TaskRowsPatch = (rows: Task[]) => Task[];

const rowListeners = new Set<
	(projectId: string, patch: TaskRowsPatch) => void
>();

export function onTaskRowsPatched(
	listener: (projectId: string, patch: TaskRowsPatch) => void,
): () => void {
	rowListeners.add(listener);
	return () => {
		rowListeners.delete(listener);
	};
}

async function patchTaskRows(
	queryClient: QueryClient,
	projectId: string,
	fn: (task: Record<string, unknown>) => Record<string, unknown> | null,
	// False while the change is still being saved: a list asked again now would
	// answer with the old rows.
	{ askAgain = true } = {},
): Promise<void> {
	const lists = {
		predicate: (q: { queryKey: QueryKey }) =>
			isTaskListKey(q.queryKey, projectId),
	};
	// A fetch already in flight was asked before the change: left running, it
	// would put the old rows back. It is cancelled here and asked again below.
	const inFlight = new Set(
		queryClient.getQueryCache().findAll({ ...lists, fetchStatus: "fetching" }),
	);
	const cancelled = queryClient.cancelQueries(lists);
	// Listeners first: they may compare the cached rows with the patched ones.
	for (const listener of rowListeners) {
		listener(projectId, (rows) => mapRows(rows, fn) as Task[]);
	}
	queryClient.setQueriesData(lists, (data: unknown) => mapRows(data, fn));
	await cancelled;
	// Not every caller invalidates all of these, and a first load has no rows to
	// fall back on. One the caller has already restarted is left running.
	if (inFlight.size > 0) {
		void queryClient.refetchQueries(
			{
				predicate: (q) =>
					inFlight.has(q) && (askAgain || q.state.data === undefined),
			},
			{ cancelRefetch: false },
		);
	}
}

// What a task adds to a column's summed field, as the server sums it.
function summed(task: Task, field: string): number {
	const value =
		field === "story_points" ? task.story_points : task.custom_fields?.[field];
	const n = Number(value ?? 0);
	return Number.isFinite(n) ? n : 0;
}

/**
 * Moves a task view's cells along with the rows a patch is about to change,
 * before the server is asked again: a task changing column or swimlane moves to
 * its new cell, and the counts and sums in the headers follow. Call it from an
 * onTaskRowsPatched listener.
 */
export function adjustColumnTotals(
	queryClient: QueryClient,
	projectId: string,
	patch: TaskRowsPatch,
	view: {
		/** The columns a task belongs in. */
		columnsOf: (task: Task) => string[];
		/** The swimlane a task belongs in; unset without swimlanes. */
		laneOf?: (task: Task) => string;
		/** Whether the view shows a column (one with no tasks has no cell). */
		isShown: (column: string) => boolean;
		/** The field the columns sum, if they show a sum. */
		sumField?: string;
	},
): void {
	const sumField = view.sumField === "count" ? undefined : view.sumField;
	const laneOf = view.laneOf ?? (() => "__all");

	for (const q of queryClient.getQueryCache().findAll({
		queryKey: ["projects", projectId, "tasks", "view"],
		type: "active",
	})) {
		queryClient.setQueryData<TaskViewResult>(q.queryKey, (old) => {
			if (!old) return old;
			const rows = new Map<string, Task>();
			for (const cell of old.cells) {
				for (const row of cell.items) rows.set(row.id, row);
			}
			const columns = new Map(old.columns.map((c) => [c.key, { ...c }]));
			const cells = new Map(
				old.cells.map((c) => [JSON.stringify([c.column, c.swimlane]), c]),
			);
			const editCell = (
				column: string,
				swimlane: string,
				edit: (cell: TaskViewCell) => TaskViewCell,
			) => {
				const key = JSON.stringify([column, swimlane]);
				cells.set(
					key,
					edit(
						cells.get(key) ?? {
							column,
							swimlane,
							items: [],
							total: 0,
							next_cursor: null,
						},
					),
				);
			};

			let changed = false;
			for (const before of rows.values()) {
				const [after] = patch([before]);
				if (after === before) continue;
				changed = true;
				const from = view.columnsOf(before);
				const to = after ? view.columnsOf(after) : [];
				const fromLane = laneOf(before);
				const toLane = after ? laneOf(after) : fromLane;

				for (const [task, keys, lane, sign] of [
					[before, from, fromLane, -1],
					[after, to, toLane, 1],
				] as const) {
					if (!task) continue;
					for (const key of keys) {
						const column = columns.get(key) ?? {
							key,
							total: 0,
							field_sum: sumField ? 0 : null,
						};
						column.total += sign;
						if (sumField) {
							column.field_sum =
								(column.field_sum ?? 0) + sign * summed(task, sumField);
						}
						columns.set(key, column);
						editCell(key, lane, (c) => ({ ...c, total: c.total + sign }));
					}
				}

				// Without a column to show it in, the row stays where it is.
				if (!after || !to.some(view.isShown)) continue;
				if (fromLane === toLane && same(from, to)) continue;
				for (const key of from) {
					if (to.includes(key) && fromLane === toLane) continue;
					editCell(key, fromLane, (c) => ({
						...c,
						items: c.items.filter((t) => t.id !== after.id),
					}));
				}
				for (const key of to) {
					editCell(key, toLane, (c) =>
						c.items.some((t) => t.id === after.id)
							? c
							: // Last, where a sorted view shows the gap it is dropped into.
								{ ...c, items: [...c.items, after] },
					);
				}
			}
			if (!changed) return old;
			const next = [...columns.values()];
			pendingByClient
				.get(queryClient)
				?.totals.set(q.queryHash, { columns: next });
			return { ...old, columns: next, cells: [...cells.values()] };
		});
	}
}

// Unlike isStaleSnapshot, an equal version is not newer: a mutation's own
// response is applied over the copy it was computed from.
function isNewer(copy: object, than: object): boolean {
	const have = (copy as { version?: unknown }).version;
	const got = (than as { version?: unknown }).version;
	return typeof have === "number" && typeof got === "number" && have > got;
}

/** Writes tasks as a mutation returned them into the cache. */
export async function applySavedTasks(
	queryClient: QueryClient,
	projectId: string,
	tasks: readonly Task[],
): Promise<void> {
	if (tasks.length === 0) return;
	const byId = new Map<string, Record<string, unknown>>(
		tasks.map((task) => [task.id, { ...task }]),
	);
	for (const task of tasks) {
		const queryKey = ["projects", projectId, "tasks", task.id];
		void queryClient.cancelQueries({ queryKey, exact: true });
		// A newer copy, from a refetch or a live change, is left alone.
		queryClient.setQueryData(queryKey, (old: unknown) =>
			isRecord(old) && isNewer(old, task)
				? old
				: withPending(queryClient, task),
		);
	}
	await patchTaskRows(queryClient, projectId, (row) => {
		const saved = byId.get(row.id as string);
		if (!saved) return row;
		// Only a copy that is newer than the response is left alone.
		if (isNewer(row, saved)) return row;
		return withPending(queryClient, mergeTask(row, saved));
	});
}

/** Takes deleted tasks out of every cached list. */
export async function applyDeletedTasks(
	queryClient: QueryClient,
	projectId: string,
	taskIds: readonly string[],
): Promise<void> {
	if (taskIds.length === 0) return;
	const gone = new Set(taskIds);
	await patchTaskRows(queryClient, projectId, (row) =>
		gone.has(row.id as string) ? null : row,
	);
}

// ── Changes still being saved ────────────────────────────────────────────────
//
// An edit is shown as soon as it is made and taken back only if saving fails.
// Until the server answers, whatever else writes the cache (a refetch, the
// response to an earlier edit) has the pending edits applied on top of it.

type Row = Record<string, unknown>;

interface PendingTasks {
	changes: Map<string, Row[]>;
	/** The column totals as adjusted for these edits, by query hash: a refetch
	 *  answered before the save would put the old ones back. */
	totals: Map<string, Row>;
	unsubscribe: () => void;
}

const pendingByClient = new WeakMap<QueryClient, PendingTasks>();

const same = (a: unknown, b: unknown) =>
	JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

// A row with an edit's fields applied, or the row itself when they already are.
// The description is left to the editor that owns it.
function withChanges(row: Row, changes: Row): Row {
	let next: Row | null = null;
	for (const [field, given] of Object.entries(changes)) {
		if (given === undefined || field === "description") continue;
		let key = field;
		let value = given;
		if (field === "custom_fields") {
			value = { ...(row.custom_fields as Row), ...(given as Row) };
		} else if (field === "add_assignee_ids") {
			key = "assignee_ids";
			value = [
				...new Set([
					...((row.assignee_ids as string[] | undefined) ?? []),
					...(given as string[]),
				]),
			];
		}
		if (same(row[key], value)) continue;
		next ??= { ...row };
		next[key] = value;
		// The embedded people follow their ids.
		if (key === "assignee_ids") delete next.assignees;
		if (key === "reporter_id") delete next.reporter;
	}
	return next ?? row;
}

function withPending(queryClient: QueryClient, row: object): Row {
	const changes = pendingByClient
		.get(queryClient)
		?.changes.get((row as Row).id as string);
	return (changes ?? []).reduce(withChanges, row as Row);
}

function watchRefetches(queryClient: QueryClient) {
	return queryClient.getQueryCache().subscribe((event) => {
		if (event.type !== "updated" || event.action.type !== "success") return;
		// Writes made here, not an answer from the server.
		if (event.action.manual) return;
		const key = event.query.queryKey;
		const overlay = (row: Row) => withPending(queryClient, row);
		// Edits may be pending in any project: each list is read as its own.
		if (isTaskListKey(key, String(key[1]))) {
			const data = event.query.state.data;
			let next = mapRows(data, overlay);
			const totals = pendingByClient
				.get(queryClient)
				?.totals.get(event.query.queryHash);
			if (totals && isRecord(next)) next = { ...next, ...totals };
			if (next !== data) queryClient.setQueryData(key, next);
		} else if (key[2] === "tasks" && key.length === 4) {
			const data = event.query.state.data;
			if (!isRecord(data)) return;
			const next = overlay(data);
			if (next !== data) queryClient.setQueryData(key, next);
		}
	});
}

export interface TaskChange {
	/** The server saved these: show them as it returned them. */
	commit: (saved: readonly Task[]) => void;
	/** Saving failed: take the edit back (for all its tasks, or some). */
	rollback: (taskIds?: readonly string[]) => void;
}

/** Shows edits to tasks at once, ahead of the request that saves them. */
export function beginTaskChange(
	queryClient: QueryClient,
	projectId: string,
	edits: ReadonlyMap<string, object>,
): TaskChange {
	let pending = pendingByClient.get(queryClient);
	if (!pending) {
		pending = {
			changes: new Map(),
			totals: new Map(),
			unsubscribe: watchRefetches(queryClient),
		};
		pendingByClient.set(queryClient, pending);
	}
	const open = new Set(edits.keys());
	for (const [id, edit] of edits) {
		pending.changes.set(id, [...(pending.changes.get(id) ?? []), edit as Row]);
	}

	// Each task as it was, to go back to.
	const before = new Map<string, Row>();
	const apply = (row: Row) => {
		const edit = edits.get(row.id as string) as Row | undefined;
		if (!edit) return row;
		const next = withChanges(row, edit);
		if (next !== row && !before.has(row.id as string)) {
			before.set(row.id as string, row);
		}
		return next;
	};
	for (const id of edits.keys()) {
		const queryKey = ["projects", projectId, "tasks", id];
		void queryClient.cancelQueries({ queryKey, exact: true });
		queryClient.setQueryData(queryKey, (old: unknown) =>
			isRecord(old) ? apply(old) : old,
		);
	}
	void patchTaskRows(queryClient, projectId, apply, { askAgain: false });

	const settle = (ids: readonly string[]) => {
		const settled = ids.filter((id) => open.delete(id));
		const current = pendingByClient.get(queryClient);
		if (!current) return settled;
		for (const id of settled) {
			const left = (current.changes.get(id) ?? []).filter(
				(c) => c !== edits.get(id),
			);
			if (left.length > 0) current.changes.set(id, left);
			else current.changes.delete(id);
		}
		if (current.changes.size === 0) {
			current.unsubscribe();
			pendingByClient.delete(queryClient);
		}
		return settled;
	};

	return {
		commit: (saved) => {
			settle([...open]);
			void applySavedTasks(queryClient, projectId, saved);
		},
		rollback: (taskIds) => {
			const failed = new Set(settle(taskIds ?? [...open]));
			if (failed.size === 0) return;
			// Only fields that still show this edit go back.
			const undo = (row: Row) => {
				const id = row.id as string;
				const was = before.get(id);
				if (!failed.has(id) || !was) return row;
				const shown = withChanges(was, edits.get(id) as Row);
				const next = { ...row };
				for (const key of Object.keys(shown)) {
					if (same(shown[key], was[key]) || !same(row[key], shown[key])) {
						continue;
					}
					next[key] = was[key];
					if (key === "assignee_ids") next.assignees = was.assignees;
					if (key === "reporter_id") next.reporter = was.reporter;
				}
				return withPending(queryClient, next);
			};
			for (const id of failed) {
				queryClient.setQueryData(
					["projects", projectId, "tasks", id],
					(old: unknown) => (isRecord(old) ? undo(old) : old),
				);
			}
			void patchTaskRows(queryClient, projectId, undo);
			void queryClient.invalidateQueries({
				predicate: (q) =>
					isTaskListKey(q.queryKey, projectId) ||
					(q.queryKey[2] === "tasks" && failed.has(q.queryKey[3] as string)),
			});
		},
	};
}

/** beginTaskChange around the request that saves one task. */
export async function saveTaskOptimistically(
	queryClient: QueryClient,
	projectId: string,
	taskId: string,
	edit: object,
	request: () => Promise<Task>,
): Promise<Task> {
	const change = beginTaskChange(
		queryClient,
		projectId,
		new Map([[taskId, edit]]),
	);
	try {
		const saved = await request();
		change.commit([saved]);
		return saved;
	} catch (err) {
		change.rollback();
		throw err;
	}
}

// ── Sprints ──────────────────────────────────────────────────────────────────

// A sprint list is cursor-paged, filtered by status, searched and sorted by
// name: these are the fields that can move a sprint in or out of one.
const SPRINT_LIST_FIELDS = [
	"name",
	"status",
	"start_date",
	"end_date",
] as const;

export function isSprintListKey(key: QueryKey, projectId: string): boolean {
	return (
		key[0] === "projects" &&
		key[1] === projectId &&
		key[2] === "sprints" &&
		key[3] === "list"
	);
}

/** Applies a sprint.created / updated / completed / deleted change. */
export function applySprintChange(
	queryClient: QueryClient,
	projectId: string,
	event: RealtimeEvent,
): PatchResult {
	const { change } = event;
	if (!change || change.entityType !== "sprint") return "unhandled";
	const sprintId = change.entityId;
	if (!sprintId) return "unhandled";
	const detailKey = ["projects", projectId, "sprints", sprintId] as const;
	const lists = {
		predicate: (q: { queryKey: QueryKey }) =>
			isSprintListKey(q.queryKey, projectId),
	};
	const own = isOwnOp(change.clientOpId);
	const refetchLists = () =>
		void queryClient.invalidateQueries({
			...lists,
			refetchType: own ? "none" : "active",
		});

	if (event.type === "sprint.deleted") {
		queryClient.removeQueries({ queryKey: detailKey, exact: true });
		queryClient.setQueriesData(lists, (data: unknown) =>
			mapRows(data, (r) => (r.id === sprintId ? null : r)),
		);
		refetchLists();
		return "patched";
	}

	const entity = change.entity;
	if (!isRecord(entity) || entity.id !== sprintId) return "unhandled";

	if (event.type === "sprint.created") {
		queryClient.setQueryData(detailKey, (old: unknown) =>
			isRecord(old) ? { ...old, ...entity } : entity,
		);
		refetchLists();
		return "patched";
	}

	if (event.type === "sprint.updated" || event.type === "sprint.completed") {
		let seen = 0;
		let applied = 0;
		queryClient.setQueryData(detailKey, (old: unknown) => {
			if (!isRecord(old)) return old;
			seen++;
			if (isStaleSnapshot(old, entity)) return old;
			applied++;
			return { ...old, ...entity };
		});
		let found = false;
		let moved = false;
		queryClient.setQueriesData(lists, (data: unknown) =>
			mapRows(data, (r) => {
				if (r.id !== sprintId) return r;
				found = true;
				seen++;
				if (isStaleSnapshot(r, entity)) return r;
				applied++;
				if (SPRINT_LIST_FIELDS.some((f) => r[f] !== entity[f])) moved = true;
				return { ...r, ...entity };
			}),
		);
		if (seen > 0 && applied === 0) return "patched";
		// A sprint in no cached list may belong in one; one whose filter fields
		// changed may have to leave or move.
		if (!found || moved) refetchLists();
		return "patched";
	}

	return "unhandled";
}

// ── Environments ─────────────────────────────────────────────────────────────

/**
 * Applies environment.status_changed. The event already says what changed
 * (the new status and any error), so the environment's query and its row in
 * every cached list are updated in place. A transition can also move other
 * fields (a port, the last activity), so the one environment being viewed is
 * refetched; no list is.
 */
export function applyEnvironmentStatus(
	queryClient: QueryClient,
	projectId: string,
	payload: Record<string, unknown>,
): PatchResult {
	const id = payload.environment_id;
	const status = payload.status;
	if (typeof id !== "string" || !id || typeof status !== "string") {
		return "unhandled";
	}
	const fields = {
		status,
		error_message:
			typeof payload.error_message === "string" ? payload.error_message : null,
	};
	const detailKey = ["projects", projectId, "environments", id] as const;
	queryClient.setQueryData(detailKey, (old: unknown) =>
		isRecord(old) ? { ...old, ...fields } : old,
	);
	queryClient.setQueriesData(
		{
			predicate: (q) =>
				q.queryKey[0] === "projects" &&
				q.queryKey[1] === projectId &&
				q.queryKey[2] === "environments" &&
				q.queryKey[3] === "list",
		},
		(data: unknown) =>
			mapRows(data, (r) => (r.id === id ? { ...r, ...fields } : r)),
	);
	void queryClient.invalidateQueries({
		queryKey: detailKey,
		exact: true,
		refetchType: "active",
	});
	return "patched";
}
