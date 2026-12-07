import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Task } from "@/lib/interaction-api";
import { toBulkChanges } from "./bulk-task-actions";
import {
	idsBetween,
	SELECTABLE_TASK_ATTR,
	selectionIncluding,
	useTaskSelection,
} from "./task-selection";

vi.mock("@/lib/shortcuts/keymap", () => ({ isMacPlatform: () => false }));

const task = (id: string, overrides: Partial<Task> = {}): Task =>
	({
		id,
		project_id: "p",
		task_number: 1,
		title: id,
		sprint_id: null,
		...overrides,
	}) as Task;

beforeEach(() => {
	useTaskSelection.getState().setScope(null);
	useTaskSelection.getState().setScope("view-1");
});

describe("useTaskSelection", () => {
	it("toggles a task and anchors ranges on it", () => {
		const s = useTaskSelection.getState();
		s.toggle(task("a"));
		expect([...useTaskSelection.getState().selected.keys()]).toEqual(["a"]);
		expect(useTaskSelection.getState().anchorId).toBe("a");
		s.toggle(task("a"));
		expect(useTaskSelection.getState().selected.size).toBe(0);
	});

	it("clears when the scope (view) changes, not when it is set again", () => {
		const s = useTaskSelection.getState();
		s.add([task("a"), task("b")]);
		s.setScope("view-1");
		expect(useTaskSelection.getState().selected.size).toBe(2);
		s.setScope("view-2");
		expect(useTaskSelection.getState().selected.size).toBe(0);
	});

	it("removes tasks and drops an anchor that is no longer selected", () => {
		const s = useTaskSelection.getState();
		s.toggle(task("a"));
		s.add([task("b")]);
		s.remove(["a"]);
		expect([...useTaskSelection.getState().selected.keys()]).toEqual(["b"]);
		expect(useTaskSelection.getState().anchorId).toBeNull();
	});

	it("refreshes the snapshots of selected tasks only", () => {
		const s = useTaskSelection.getState();
		s.add([task("a")]);
		s.refresh([task("a", { title: "new" }), task("z")]);
		const { selected } = useTaskSelection.getState();
		expect(selected.get("a")?.title).toBe("new");
		expect(selected.has("z")).toBe(false);
	});
});

describe("selectionIncluding", () => {
	it("is the whole selection only for one of two or more selected tasks", () => {
		const s = useTaskSelection.getState();
		s.add([task("a")]);
		expect(selectionIncluding("a")).toBeNull();
		s.add([task("b")]);
		expect(selectionIncluding("a")?.map((t) => t.id)).toEqual(["a", "b"]);
		expect(selectionIncluding("c")).toBeNull();
	});
});

describe("idsBetween", () => {
	const root = () => {
		const div = document.createElement("div");
		for (const id of ["a", "b", "c", "d", "b"]) {
			const row = document.createElement("div");
			row.setAttribute(SELECTABLE_TASK_ATTR, id);
			div.appendChild(row);
		}
		return div;
	};

	it("returns the ids between two tasks in screen order, either direction", () => {
		expect(idsBetween(root(), "b", "d")).toEqual(["b", "c", "d"]);
		expect(idsBetween(root(), "d", "a")).toEqual(["a", "b", "c", "d"]);
	});

	it("is null when either end is not on screen", () => {
		expect(idsBetween(root(), "a", "zz")).toBeNull();
	});
});

describe("toBulkChanges", () => {
	it("leaves out a sprint that only keeps the dragged task where it is", () => {
		const dragged = task("a", { sprint_id: "s1" });
		expect(
			toBulkChanges({ status_id: "done", sprint_id: "s1" }, dragged),
		).toEqual({ status_id: "done" });
	});

	it("keeps a sprint change and drops the per-task assignment mode", () => {
		const dragged = task("a", { sprint_id: "s1" });
		expect(
			toBulkChanges(
				{ sprint_id: "s2", assignment_mode: "manual", assignee_ids: [] },
				dragged,
			),
		).toEqual({ sprint_id: "s2", assignee_ids: [] });
	});

	it("treats a dragged task with no sprint as the backlog", () => {
		expect(
			toBulkChanges({ status_id: "x", sprint_id: null }, task("a")),
		).toEqual({ status_id: "x" });
	});
});
