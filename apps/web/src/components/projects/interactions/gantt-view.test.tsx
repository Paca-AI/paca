// Tests for gantt-view.tsx: row drag-and-drop, zoom, rescheduling and
// dependency arrows.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Task, ViewConfig } from "@/lib/interaction-api";
import { getMemberDirectory } from "@/lib/member-directory";
import type { ProjectMember, TaskStatus } from "@/lib/project-api";
import { GanttView } from "./gantt-view";

const notifyError = vi.hoisted(() => vi.fn());
vi.mock("@/lib/notify", () => ({ notifyError }));
const toastAdd = vi.hoisted(() => vi.fn());
vi.mock("@/components/ui/toast", () => ({ toast: { add: toastAdd } }));

const PROJECT_ID = "proj-1";
const SPRINT_ID = "sprint-99";

const statuses: TaskStatus[] = [
	{
		id: "status-todo",
		project_id: PROJECT_ID,
		name: "Todo",
		color: "#aaa",
		position: 1,
		category: "todo" as const,
		created_at: "2026-01-01",
		updated_at: "2026-01-01",
	},
	{
		id: "status-done",
		project_id: PROJECT_ID,
		name: "Done",
		color: "#0f0",
		position: 2,
		category: "done",
		created_at: "2026-01-01",
		updated_at: "2026-01-01",
	},
];

const makeTask = (overrides: Partial<Task> = {}): Task => ({
	id: "task-1",
	project_id: PROJECT_ID,
	title: "Do the thing",
	task_number: 0,
	sprint_id: SPRINT_ID,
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

// ── Helpers ───────────────────────────────────────────────────────────────────

function createDt() {
	const store: Record<string, string> = {};
	return {
		setData: (k: string, v: string) => {
			store[k] = v;
		},
		getData: (k: string) => store[k] ?? "",
		effectAllowed: "move" as DataTransfer["effectAllowed"],
		dropEffect: "move" as DataTransfer["dropEffect"],
	};
}

const onMoveToColumn = vi.fn();
const onReorderTask = vi.fn();

// The assignee picker and the Jev check read through React Query.
function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

function renderGantt(
	tasks: Task[],
	overrides: Partial<Parameters<typeof GanttView>[0]> = {},
) {
	return render(
		<GanttView
			tasks={tasks}
			statuses={statuses}
			taskTypes={[]}
			canEdit={true}
			manualSort={false}
			onMoveToColumn={onMoveToColumn}
			onReorderTask={onReorderTask}
			onCreateTask={vi.fn()}
			onTaskClick={vi.fn()}
			{...overrides}
		/>,
		{ wrapper },
	);
}

/** The draggable row wrapping a task title. */
function rowOf(title: string) {
	return screen.getByText(title).closest("[draggable]") as HTMLElement;
}

/** Start a drag and flush the deferred `draggingId` update. */
async function startDrag(title: string, dt: ReturnType<typeof createDt>) {
	fireEvent.dragStart(rowOf(title), { dataTransfer: dt });
	await act(async () => {
		await new Promise((r) => setTimeout(r, 5));
	});
}

function groupOf(label: string) {
	return screen.getByText(label).closest("[data-gantt-group]") as HTMLElement;
}

beforeEach(() => {
	onMoveToColumn.mockClear();
	onReorderTask.mockClear();
	notifyError.mockClear();
	toastAdd.mockClear();
});

describe("GanttView row drag and drop", () => {
	it("moves a task to another status and keeps its sprint_id", async () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha", sprint_id: SPRINT_ID })]);
		const dt = createDt();
		await startDrag("Alpha", dt);

		const done = groupOf("Done");
		fireEvent.dragOver(done, { dataTransfer: dt });
		fireEvent.drop(done, { dataTransfer: dt });

		expect(onMoveToColumn).toHaveBeenCalledWith("t1", {
			status_id: "status-done",
			sprint_id: SPRINT_ID,
		});
	});

	it("does not move when dropped on the same group", async () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha" })]);
		const dt = createDt();
		await startDrag("Alpha", dt);

		fireEvent.drop(groupOf("Todo"), { dataTransfer: dt });

		expect(onMoveToColumn).not.toHaveBeenCalled();
		expect(onReorderTask).not.toHaveBeenCalled();
	});

	it("reorders on a same-group row drop under manual sort (lands before target)", async () => {
		renderGantt(
			[
				makeTask({ id: "t1", title: "Alpha" }),
				makeTask({ id: "t2", title: "Beta" }),
				makeTask({ id: "t3", title: "Gamma" }),
			],
			{ manualSort: true },
		);
		const dt = createDt();
		await startDrag("Alpha", dt);

		fireEvent.drop(rowOf("Gamma"), { dataTransfer: dt });

		// src index 0 < target index 2 → lands at 1 (before Gamma).
		expect(onReorderTask).toHaveBeenCalledWith("status-todo", "t1", 1);
		expect(onMoveToColumn).not.toHaveBeenCalled();
	});

	it("does not reorder when sort is not manual", async () => {
		renderGantt([
			makeTask({ id: "t1", title: "Alpha" }),
			makeTask({ id: "t2", title: "Beta" }),
		]);
		const dt = createDt();
		await startDrag("Alpha", dt);

		fireEvent.drop(rowOf("Beta"), { dataTransfer: dt });

		expect(onReorderTask).not.toHaveBeenCalled();
	});

	it("rows are not draggable and no empty groups appear when canEdit=false", async () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha" })], {
			canEdit: false,
		});
		expect(rowOf("Alpha").getAttribute("draggable")).toBe("false");

		await startDrag("Alpha", createDt());
		expect(screen.queryByText("Done")).not.toBeInTheDocument();
		expect(onMoveToColumn).not.toHaveBeenCalled();
	});

	it("shows empty groups as drop targets only while dragging", async () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha" })]);
		expect(screen.queryByText("Done")).not.toBeInTheDocument();

		await startDrag("Alpha", createDt());
		expect(screen.getByText("Done")).toBeInTheDocument();
	});

	it("does not offer status columns filtered out by the view as drop targets", async () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha" })], {
			viewConfig: {
				filters: {
					statuses: { all: false, items: { "status-todo": true } },
				},
			},
		});
		await startDrag("Alpha", createDt());

		expect(screen.getByText("Todo")).toBeInTheDocument();
		expect(screen.queryByText("Done")).not.toBeInTheDocument();
	});
});

describe("GanttView group header", () => {
	it("pins the group label to the left edge like the task column", () => {
		const label =
			"Waiting for cross functional planning and stakeholder approval before implementation can begin";
		renderGantt([makeTask({ id: "t1", title: "Alpha" })], {
			statuses: [{ ...statuses[0], name: label }, statuses[1]],
			columnBy: "status",
		});
		const groupLabel = screen.getByText(label);
		const pinned = groupLabel.closest(".sticky") as HTMLElement;
		const count = groupLabel.nextElementSibling as HTMLElement;
		const taskColumn = screen
			.getByText("Alpha")
			.closest(".sticky") as HTMLElement;
		const handle = screen.getByTestId("gantt-task-column-resize-handle");
		const header = screen.getByText("Task").closest(".sticky") as HTMLElement;
		const initialWidth = taskColumn.style.width;

		expect(pinned).toHaveClass("sticky", "left-0");
		expect(pinned).toHaveTextContent(`${label}1`);
		expect(count).toHaveTextContent(/^1$/);
		expect(initialWidth).toMatch(/^\d+px$/);
		expect(header.style.width).toBe(initialWidth);
		expect.soft(pinned.style.width).toBe(taskColumn.style.width);
		expect.soft(pinned.style.width).toBe(header.style.width);
		expect.soft(pinned).toHaveClass("shrink-0");
		expect.soft(groupLabel).toHaveClass("min-w-0", "truncate");
		expect.soft(count).toHaveClass("shrink-0");

		const resizeKey =
			Number.parseFloat(initialWidth) ===
			Number(handle.getAttribute("aria-valuemin"))
				? "End"
				: "Home";
		act(() => {
			handle.dispatchEvent(
				new KeyboardEvent("keydown", { key: resizeKey, bubbles: true }),
			);
		});
		act(() => {
			handle.dispatchEvent(
				new KeyboardEvent("keyup", { key: resizeKey, bubbles: true }),
			);
		});

		expect(taskColumn.style.width).not.toBe(initialWidth);
		expect(header.style.width).toBe(taskColumn.style.width);
		expect.soft(pinned.style.width).toBe(taskColumn.style.width);
		expect.soft(pinned.style.width).toBe(header.style.width);
		expect(pinned).toHaveClass("sticky", "left-0");
		expect(pinned).toHaveTextContent(`${label}1`);
		expect(count).toHaveTextContent(/^1$/);
	});
});

// ── Zoom, rescheduling and dependencies ──────────────────────────────────────

/** The bar of a task (rows without dates have none). */
function barOf(taskId: string) {
	return document.querySelector(
		`[data-gantt-bar="${taskId}"]`,
	) as HTMLElement | null;
}

/** Drags `el` horizontally by `dx` pixels with a pointer. */
function pointerDrag(el: HTMLElement, dx: number, target: HTMLElement = el) {
	fireEvent.pointerDown(el, { button: 0, pointerId: 1, clientX: 100 });
	fireEvent.pointerMove(target, { pointerId: 1, clientX: 100 + dx });
	fireEvent.pointerUp(target, { pointerId: 1, clientX: 100 + dx });
}

// Two-day task on Mar 10–12, 2026; the day zoom draws 40px per day.
const dated = (overrides: Partial<Task> = {}) =>
	makeTask({
		id: "t1",
		title: "Alpha",
		start_date: "2026-03-10T00:00:00Z",
		due_date: "2026-03-12T00:00:00Z",
		...overrides,
	});

describe("GanttView zoom", () => {
	it("starts at the saved zoom and remembers a new pick", () => {
		const onZoomChange = vi.fn();
		renderGantt([dated()], { zoom: "month", onZoomChange });
		const month = screen.getByRole("button", { name: "Month" });
		expect(month).toHaveAttribute("aria-pressed", "true");

		fireEvent.click(screen.getByRole("button", { name: "Day" }));

		expect(onZoomChange).toHaveBeenCalledWith("day");
		expect(screen.getByRole("button", { name: "Day" })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		expect(month).toHaveAttribute("aria-pressed", "false");
	});

	it("defaults to the week zoom and does not save an unchanged pick", () => {
		const onZoomChange = vi.fn();
		renderGantt([dated()], { onZoomChange });
		const week = screen.getByRole("button", { name: "Week" });
		expect(week).toHaveAttribute("aria-pressed", "true");
		fireEvent.click(week);
		expect(onZoomChange).not.toHaveBeenCalled();
	});

	it("scales bars with the zoom", () => {
		const { rerender } = renderGantt([dated()], { zoom: "day" });
		expect(barOf("t1")?.style.width).toBe("120px"); // 3 days × 40px
		rerender(
			<GanttView
				tasks={[dated()]}
				statuses={statuses}
				taskTypes={[]}
				zoom="week"
				onTaskClick={vi.fn()}
			/>,
		);
		expect(barOf("t1")?.style.width).toBe("60px"); // 3 days × 20px
	});

	it("has a jump-to-today button", () => {
		renderGantt([dated()]);
		fireEvent.click(screen.getByRole("button", { name: "Today" }));
	});
});

describe("GanttView rescheduling", () => {
	it("moves a bar by whole days and saves both dates", async () => {
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([dated()], { zoom: "day", onRescheduleTask });

		await act(async () => pointerDrag(barOf("t1") as HTMLElement, 85));

		expect(onRescheduleTask).toHaveBeenCalledWith(
			"t1",
			{
				start_date: "2026-03-12T00:00:00Z",
				due_date: "2026-03-14T00:00:00Z",
			},
			expect.objectContaining({ id: "t1" }),
		);
	});

	it("drags an edge to change only that date", async () => {
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([dated()], { zoom: "day", onRescheduleTask });
		const bar = barOf("t1") as HTMLElement;

		await act(async () =>
			pointerDrag(
				bar.querySelector('[data-gantt-handle="end"]') as HTMLElement,
				40,
				bar,
			),
		);
		expect(onRescheduleTask).toHaveBeenLastCalledWith(
			"t1",
			{
				due_date: "2026-03-13T00:00:00Z",
			},
			expect.objectContaining({ id: "t1" }),
		);

		await act(async () =>
			pointerDrag(
				bar.querySelector('[data-gantt-handle="start"]') as HTMLElement,
				-80,
				bar,
			),
		);
		expect(onRescheduleTask).toHaveBeenLastCalledWith(
			"t1",
			{
				start_date: "2026-03-08T00:00:00Z",
			},
			expect.objectContaining({ id: "t1" }),
		);
	});

	it("keeps the edge handle while a drag shrinks the bar below the handle size", async () => {
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		// Four days at 6px each is 24px wide; one day off the start leaves 18px.
		renderGantt([dated({ due_date: "2026-03-13T00:00:00Z" })], {
			zoom: "month",
			onRescheduleTask,
		});
		const bar = barOf("t1") as HTMLElement;
		const handle = bar.querySelector(
			'[data-gantt-handle="start"]',
		) as HTMLElement;

		fireEvent.pointerDown(handle, { button: 0, pointerId: 1, clientX: 100 });
		fireEvent.pointerMove(bar, { pointerId: 1, clientX: 106 });
		expect(handle.isConnected).toBe(true);
		await act(async () =>
			fireEvent.pointerUp(bar, { pointerId: 1, clientX: 106 }),
		);

		expect(onRescheduleTask).toHaveBeenCalledWith(
			"t1",
			{
				start_date: "2026-03-11T00:00:00Z",
			},
			expect.objectContaining({ id: "t1" }),
		);
	});

	it("shows the new dates while saving and offers an undo", async () => {
		let resolve: (v: unknown) => void = () => {};
		const onRescheduleTask = vi
			.fn()
			.mockImplementationOnce(() => new Promise((r) => (resolve = r)))
			.mockResolvedValue({});
		renderGantt([dated()], { zoom: "day", onRescheduleTask });
		const startDay = barOf("t1")?.dataset.start;

		await act(async () => pointerDrag(barOf("t1") as HTMLElement, 40));
		// Optimistic: drawn one day later before the save resolves.
		expect(Number(barOf("t1")?.dataset.start)).toBe(Number(startDay) + 1);
		expect(toastAdd).not.toHaveBeenCalled();

		await act(async () => resolve({}));
		expect(toastAdd).toHaveBeenCalledTimes(1);
		const { actionProps } = toastAdd.mock.calls[0][0];

		await act(async () => actionProps.onClick());
		expect(onRescheduleTask).toHaveBeenLastCalledWith(
			"t1",
			{
				start_date: "2026-03-10T00:00:00Z",
				due_date: "2026-03-12T00:00:00Z",
			},
			expect.objectContaining({ id: "t1" }),
		);
	});

	it("puts the bar back and reports the error when the save fails", async () => {
		const onRescheduleTask = vi.fn().mockRejectedValue(new Error("nope"));
		renderGantt([dated()], { zoom: "day", onRescheduleTask });
		const startDay = barOf("t1")?.dataset.start;

		await act(async () => pointerDrag(barOf("t1") as HTMLElement, 120));

		expect(onRescheduleTask).toHaveBeenCalled();
		expect(barOf("t1")?.dataset.start).toBe(startDay);
		expect(notifyError).toHaveBeenCalledWith(
			expect.any(Error),
			"Couldn't reschedule the task",
		);
		expect(toastAdd).not.toHaveBeenCalled();
	});

	it("opens the task on a plain click but not after a drag", async () => {
		const onTaskClick = vi.fn();
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([dated()], { zoom: "day", onRescheduleTask, onTaskClick });
		const bar = barOf("t1") as HTMLElement;

		await act(async () => {
			pointerDrag(bar, 40);
			fireEvent.click(bar);
		});
		expect(onTaskClick).not.toHaveBeenCalled();

		await act(async () => {
			await new Promise((r) => setTimeout(r, 5));
		});
		fireEvent.click(bar);
		expect(onTaskClick).toHaveBeenCalledTimes(1);
	});

	it("cancels a drag on Escape without opening the task", async () => {
		const onTaskClick = vi.fn();
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([dated()], { zoom: "day", onRescheduleTask, onTaskClick });
		const bar = barOf("t1") as HTMLElement;
		const startDay = bar.dataset.start;

		fireEvent.pointerDown(bar, { button: 0, pointerId: 1, clientX: 100 });
		fireEvent.pointerMove(bar, { pointerId: 1, clientX: 180 });
		expect(bar.dataset.start).not.toBe(startDay);
		fireEvent.keyDown(window, { key: "Escape" });
		expect(bar.dataset.start).toBe(startDay);
		fireEvent.pointerMove(bar, { pointerId: 1, clientX: 260 });
		fireEvent.pointerUp(bar, { pointerId: 1, clientX: 260 });
		fireEvent.click(bar);

		expect(onRescheduleTask).not.toHaveBeenCalled();
		expect(onTaskClick).not.toHaveBeenCalled();
		expect(bar.dataset.start).toBe(startDay);
	});

	it("is read-only without edit permission", async () => {
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([dated()], {
			zoom: "day",
			canEdit: false,
			onRescheduleTask,
		});
		const bar = barOf("t1") as HTMLElement;
		expect(bar.querySelector("[data-gantt-handle]")).toBeNull();

		await act(async () => pointerDrag(bar, 80));
		expect(onRescheduleTask).not.toHaveBeenCalled();
	});
});

describe("GanttView dependencies", () => {
	const blocker = makeTask({
		id: "b1",
		title: "Design",
		start_date: "2026-03-02T00:00:00Z",
		due_date: "2026-03-06T00:00:00Z",
	});
	const link = (target: string) => ({
		id: `l-${target}`,
		source_task_id: "b1",
		target_task_id: target,
		link_type: "blocks" as const,
		created_at: "2026-01-01T00:00:00Z",
	});

	it("draws an arrow for a blocks link between two shown bars", () => {
		const after = makeTask({
			id: "a1",
			title: "Build",
			start_date: "2026-03-09T00:00:00Z",
			due_date: "2026-03-12T00:00:00Z",
		});
		renderGantt([blocker, after], { blockLinks: [link("a1")] });

		const arrows = screen
			.getByTestId("gantt-dependencies")
			.querySelectorAll(":scope > path");
		expect(arrows).toHaveLength(1);
		expect(arrows[0]).not.toHaveAttribute("data-violation");
		expect(barOf("a1")).not.toHaveAttribute("data-violation");
	});

	it("flags a blocked task that starts before its blocker ends", () => {
		const early = makeTask({
			id: "e1",
			title: "Ship",
			start_date: "2026-03-05T00:00:00Z",
			due_date: "2026-03-12T00:00:00Z",
		});
		renderGantt([blocker, early], { blockLinks: [link("e1")] });

		const arrow = screen
			.getByTestId("gantt-dependencies")
			.querySelector(":scope > path");
		expect(arrow).toHaveAttribute("data-violation", "true");
		const bar = barOf("e1") as HTMLElement;
		expect(bar).toHaveAttribute("data-violation", "true");
		expect(bar.title).toContain("Starts before “Design” ends");
	});

	it("skips links to tasks that are not shown or have no dates", () => {
		const undated = makeTask({ id: "u1", title: "Someday" });
		renderGantt([blocker, undated], {
			blockLinks: [link("u1"), link("missing")],
		});
		expect(screen.queryByTestId("gantt-dependencies")).toBeNull();
	});

	it("draws nothing when the view hides dependencies", () => {
		const early = makeTask({
			id: "e1",
			title: "Ship",
			start_date: "2026-03-05T00:00:00Z",
		});
		renderGantt([blocker, early], {
			blockLinks: [link("e1")],
			showDependencies: false,
		});
		expect(screen.queryByTestId("gantt-dependencies")).toBeNull();
		expect(barOf("e1")).not.toHaveAttribute("data-violation");
	});
});

describe("GanttView assignees", () => {
	const member = {
		id: "member-ada",
		full_name: "Ada Lovelace",
		username: "ada",
	} as ProjectMember;
	beforeEach(() => {
		// Assignees are resolved by id through the member directory.
		getMemberDirectory(PROJECT_ID).seed([member]);
	});
	const assigned = () =>
		makeTask({ id: "a1", title: "Assigned task", assignee_ids: [member.id] });

	it("shows the assignee next to the task name by default", () => {
		renderGantt([assigned()]);
		expect(screen.getByText("AL")).toBeInTheDocument();
	});

	it("hides assignees when the view's fields leave them out", () => {
		renderGantt([assigned()], {
			viewConfig: { fields: ["importance"] } as ViewConfig,
		});
		expect(screen.queryByText("AL")).not.toBeInTheDocument();
	});

	it("does not open the task when the assignee is clicked", () => {
		const onTaskClick = vi.fn();
		renderGantt([assigned()], { onTaskClick });
		fireEvent.click(screen.getByText("AL"));
		expect(onTaskClick).not.toHaveBeenCalled();
	});
});

describe("GanttView task IDs", () => {
	it("shows the task ID with the project's prefix", () => {
		renderGantt([makeTask({ task_number: 7 })], { taskIdPrefix: "PACA" });
		expect(screen.getByText("PACA-7")).toBeInTheDocument();
	});

	it("falls back to #n when the project has no prefix", () => {
		renderGantt([makeTask({ task_number: 7 })]);
		expect(screen.getByText("#7")).toBeInTheDocument();
	});
});

describe("GanttView task column resize handle", () => {
	it("spans the full chart height outside the header row and stays aligned with leftColW", () => {
		renderGantt([makeTask({ id: "t1", title: "Alpha" })]);

		const handle = screen.getByTestId("gantt-task-column-resize-handle");
		const overlay = screen.getByTestId("gantt-task-column-resize-overlay");
		const stickyBox = handle.parentElement as HTMLElement;

		// Rendered inside the full-chart overlay rather than clipped to the h-11 header cell
		expect(overlay).toContainElement(handle);
		expect(overlay.className).toContain("absolute");
		expect(overlay.className).toContain("inset-0");
		expect(overlay.className).toContain("pointer-events-none");
		expect(stickyBox.className).toContain("sticky");
		expect(stickyBox.className).toContain("left-0");
		expect(stickyBox.className).toContain("h-full");
		expect(handle.className).toContain("pointer-events-auto");

		const initialWidth = Number(handle.getAttribute("aria-valuenow"));
		expect(stickyBox.style.width).toBe(`${initialWidth}px`);

		// Resizing via keyboard updates both aria-valuenow and the sticky container width
		fireEvent.keyDown(handle, { key: "ArrowRight" });
		const resizedWidth = Number(handle.getAttribute("aria-valuenow"));
		expect(resizedWidth).toBeGreaterThan(initialWidth);
		expect(stickyBox.style.width).toBe(`${resizedWidth}px`);
	});
});
