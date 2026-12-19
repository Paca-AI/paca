import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import {
	adjustColumnTotals,
	applyDeletedTasks,
	applySavedTasks,
	beginTaskChange,
	onTaskRowsPatched,
	saveTaskOptimistically,
} from "./cache-patch";
import type { Task, TaskViewResult } from "./interaction-api";

const P = "p1";
const ID = "11111111-1111-1111-1111-111111111111";
const OTHER = "22222222-2222-2222-2222-222222222222";

const task = (id: string, status: string, version: number) =>
	({ id, status_id: status, version, assignee_ids: [] }) as unknown as Task;

const colKey = ["projects", P, "tasks", "col", "todo", {}];
const sprintKey = ["projects", P, "sprints", "s1", "tasks", {}];
const detailKey = ["projects", P, "tasks", ID];

function seeded() {
	const qc = new QueryClient();
	qc.setQueryData(colKey, {
		items: [task(ID, "todo", 1), task(OTHER, "todo", 1)],
	});
	qc.setQueryData(sprintKey, { pages: [{ items: [task(ID, "todo", 1)] }] });
	return qc;
}

const items = (qc: QueryClient) =>
	qc.getQueryData<{ items: Task[] }>(colKey)?.items ?? [];

describe("applySavedTasks", () => {
	it("shows the saved task in every list at once", async () => {
		const qc = seeded();
		void applySavedTasks(qc, P, [task(ID, "done", 2)]);
		// Synchronous: a toast raised next already matches the view.
		expect(items(qc).map((t) => t.status_id)).toEqual(["done", "todo"]);
		expect(
			qc.getQueryData<{ pages: { items: Task[] }[] }>(sprintKey)?.pages[0]
				.items[0].status_id,
		).toBe("done");
		expect(qc.getQueryData<Task>(detailKey)?.status_id).toBe("done");
	});

	it("leaves a newer copy alone", async () => {
		const qc = seeded();
		await applySavedTasks(qc, P, [task(ID, "done", 0)]);
		expect(items(qc)[0].status_id).toBe("todo");
	});

	it("is not undone by a fetch that was already in flight", async () => {
		const qc = seeded();
		let finish: (v: unknown) => void = () => {};
		const stale = qc
			.fetchQuery({
				queryKey: colKey,
				queryFn: () => new Promise((resolve) => (finish = resolve)),
				staleTime: 0,
			})
			.catch(() => {});
		await applySavedTasks(qc, P, [task(ID, "done", 2)]);
		finish({ items: [task(ID, "todo", 1)] });
		await stale;
		expect(items(qc)[0].status_id).toBe("done");
	});

	it("asks again for a list it cancelled on its first load", async () => {
		const qc = new QueryClient();
		let calls = 0;
		const queryFn = () =>
			++calls === 1
				? new Promise<{ items: Task[] }>(() => {})
				: Promise.resolve({ items: [task(ID, "done", 2)] });
		// Watched by a view, as a first load is.
		const off = new QueryObserver(qc, { queryKey: colKey, queryFn }).subscribe(
			() => {},
		);
		await applySavedTasks(qc, P, [task(ID, "done", 2)]);
		await vi.waitFor(() => expect(items(qc)).toHaveLength(1));
		expect(calls).toBe(2);
		off();
	});

	it("reaches rows held outside the cache", async () => {
		const qc = seeded();
		let extra = [task(ID, "todo", 1)];
		const off = onTaskRowsPatched((_, patch) => {
			extra = patch(extra);
		});
		await applySavedTasks(qc, P, [task(ID, "done", 2)]);
		off();
		expect(extra[0].status_id).toBe("done");
	});
});

describe("applyDeletedTasks", () => {
	it("takes the task out of every list", async () => {
		const qc = seeded();
		await applyDeletedTasks(qc, P, [ID]);
		expect(items(qc).map((t) => t.id)).toEqual([OTHER]);
	});
});

const VIEW = ["projects", P, "tasks", "view", {}];

const cell = (column: string, items: Task[], swimlane = "__all") => ({
	column,
	swimlane,
	items,
	total: items.length,
	next_cursor: null,
});

const view = (qc: QueryClient) => qc.getQueryData<TaskViewResult>(VIEW);

const ids = (qc: QueryClient, column: string, swimlane = "__all") =>
	view(qc)
		?.cells.find((c) => c.column === column && c.swimlane === swimlane)
		?.items.map((t) => t.id);

// Views are adjusted only while something watches them.
function watch(qc: QueryClient, laneOf?: (t: Task) => string) {
	const off = new QueryObserver(qc, {
		queryKey: VIEW,
		staleTime: Number.POSITIVE_INFINITY,
	}).subscribe(() => {});
	const stop = onTaskRowsPatched((_, patch) =>
		adjustColumnTotals(qc, P, patch, {
			columnsOf: (t) => [t.status_id ?? "__none"],
			laneOf,
			isShown: (column) => ["todo", "done"].includes(column),
			sumField: "story_points",
		}),
	);
	return () => {
		stop();
		off();
	};
}

describe("adjustColumnTotals", () => {
	const scored = (id: string, status: string, points: number) =>
		({ ...task(id, status, 1), story_points: points }) as Task;

	function board() {
		const qc = new QueryClient();
		qc.setQueryData(VIEW, {
			columns: [
				{ key: "todo", total: 40, field_sum: 100 },
				{ key: "done", total: 7, field_sum: 20 },
			],
			swimlanes: [],
			cells: [
				cell("todo", [scored(ID, "todo", 3), scored(OTHER, "todo", 5)]),
				cell("done", [{ ...scored("there", "done", 1), version: 1 }]),
			],
			truncated: false,
		});
		const totals = () => view(qc)?.columns.map((c) => [c.total, c.field_sum]);
		return { qc, totals, close: watch(qc) };
	}

	it("moves the count and sum with the task, once", async () => {
		const { qc, totals, close } = board();
		const moved = { ...scored(ID, "done", 8), version: 2 };
		await applySavedTasks(qc, P, [moved]);
		await applySavedTasks(qc, P, [moved]);
		expect(totals()).toEqual([
			[39, 97],
			[8, 28],
		]);
		close();
	});

	it("lists a moved task last in its new column, at once", async () => {
		const { qc, close } = board();

		await applySavedTasks(qc, P, [{ ...scored(ID, "done", 3), version: 2 }]);

		expect(ids(qc, "todo")).toEqual([OTHER]);
		expect(ids(qc, "done")).toEqual(["there", ID]);
		close();
	});

	it("moves a task between swimlanes of one column", async () => {
		const qc = new QueryClient();
		qc.setQueryData(VIEW, {
			columns: [{ key: "todo", total: 1, field_sum: 3 }],
			swimlanes: [],
			cells: [cell("todo", [scored(ID, "todo", 3)], "low")],
			truncated: false,
		});
		const close = watch(qc, (t) => (t.story_points === 3 ? "low" : "high"));

		await applySavedTasks(qc, P, [{ ...scored(ID, "todo", 8), version: 2 }]);

		expect(ids(qc, "todo", "low")).toEqual([]);
		expect(ids(qc, "todo", "high")).toEqual([ID]);
		expect(view(qc)?.columns[0]).toMatchObject({ total: 1, field_sum: 8 });
		close();
	});

	it("takes a deleted task off", async () => {
		const { qc, totals, close } = board();
		await applyDeletedTasks(qc, P, [OTHER]);
		expect(totals()).toEqual([
			[39, 95],
			[7, 20],
		]);
		close();
	});
});

describe("saveTaskOptimistically", () => {
	const deferred = () => {
		let resolve: (t: Task) => void = () => {};
		let reject: (e: Error) => void = () => {};
		const promise = new Promise<Task>((res, rej) => {
			resolve = res;
			reject = rej;
		});
		return { promise, resolve, reject };
	};
	const statuses = (qc: QueryClient) => items(qc).map((t) => t.status_id);

	it("shows the edit before the server answers", async () => {
		const qc = seeded();
		const request = deferred();
		const saving = saveTaskOptimistically(
			qc,
			P,
			ID,
			{ status_id: "done" },
			() => request.promise,
		);
		expect(statuses(qc)).toEqual(["done", "todo"]);
		request.resolve(task(ID, "done", 2));
		await saving;
		expect(statuses(qc)).toEqual(["done", "todo"]);
		expect(items(qc)[0].version).toBe(2);
	});

	it("takes the edit back when saving fails", async () => {
		const qc = seeded();
		qc.setQueryData(detailKey, task(ID, "todo", 1));
		const request = deferred();
		const saving = saveTaskOptimistically(
			qc,
			P,
			ID,
			{ status_id: "done" },
			() => request.promise,
		);
		request.reject(new Error("refused"));
		await expect(saving).rejects.toThrow("refused");
		expect(statuses(qc)).toEqual(["todo", "todo"]);
		expect(qc.getQueryData<Task>(detailKey)?.status_id).toBe("todo");
	});

	it("keeps a later edit when an earlier one is answered", async () => {
		const qc = seeded();
		const first = deferred();
		const second = deferred();
		const a = saveTaskOptimistically(
			qc,
			P,
			ID,
			{ status_id: "doing" },
			() => first.promise,
		);
		const b = saveTaskOptimistically(
			qc,
			P,
			ID,
			{ status_id: "done" },
			() => second.promise,
		);
		first.resolve(task(ID, "doing", 2));
		await a;
		expect(statuses(qc)[0]).toBe("done");
		second.resolve(task(ID, "done", 3));
		await b;
		expect(statuses(qc)[0]).toBe("done");
	});

	it("keeps the edit over a refetch answered before the save", async () => {
		const qc = seeded();
		const request = deferred();
		const saving = saveTaskOptimistically(
			qc,
			P,
			ID,
			{ status_id: "done" },
			() => request.promise,
		);
		await qc.fetchQuery({
			queryKey: colKey,
			queryFn: () => Promise.resolve({ items: [task(ID, "todo", 1)] }),
			staleTime: 0,
		});
		expect(statuses(qc)).toEqual(["done"]);
		request.resolve(task(ID, "done", 2));
		await saving;
	});

	it("takes back only the tasks a bulk change did not reach", () => {
		const qc = seeded();
		const change = beginTaskChange(
			qc,
			P,
			new Map([
				[ID, { status_id: "done" }],
				[OTHER, { status_id: "done" }],
			]),
		);
		change.rollback([OTHER]);
		change.commit([task(ID, "done", 2)]);
		expect(statuses(qc)).toEqual(["done", "todo"]);
	});
});

describe("while a save is pending", () => {
	const never = () => new Promise<Task>(() => {});

	it("covers a refetch in a second project", async () => {
		const qc = seeded();
		void saveTaskOptimistically(qc, P, ID, { status_id: "done" }, never);
		const otherId = "33333333-3333-3333-3333-333333333333";
		const otherKey = ["projects", "p2", "tasks", "col", "todo", {}];
		const fetched = () =>
			Promise.resolve({ items: [task(otherId, "todo", 1)] });
		qc.setQueryData(otherKey, { items: [task(otherId, "todo", 1)] });
		void saveTaskOptimistically(
			qc,
			"p2",
			otherId,
			{ status_id: "done" },
			never,
		);
		await qc.fetchQuery({ queryKey: otherKey, queryFn: fetched, staleTime: 0 });
		expect(
			qc.getQueryData<{ items: Task[] }>(otherKey)?.items[0].status_id,
		).toBe("done");
	});

	it("keeps the adjusted column totals over a refetch", async () => {
		const qc = new QueryClient();
		const server = {
			columns: [{ key: "todo", total: 4 }],
			swimlanes: [],
			cells: [cell("todo", [task(ID, "todo", 1)])],
			truncated: false,
		};
		qc.setQueryData(VIEW, server);
		const close = watch(qc);
		const total = () => view(qc)?.columns[0].total;

		void saveTaskOptimistically(qc, P, ID, { status_id: "done" }, never);
		expect(total()).toBe(3);
		await qc.fetchQuery({
			queryKey: VIEW,
			queryFn: () => Promise.resolve({ ...server }),
			staleTime: 0,
		});
		expect(total()).toBe(3);
		close();
	});
});

describe("applySavedTasks and a newer detail copy", () => {
	it("does not replace it with an older response", async () => {
		const qc = seeded();
		qc.setQueryData(detailKey, task(ID, "done", 5));
		await applySavedTasks(qc, P, [task(ID, "doing", 2)]);
		expect(qc.getQueryData<Task>(detailKey)?.status_id).toBe("done");
	});
});
