// GanttView with rows from several projects (an initiative's timeline).

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Task } from "@/lib/interaction-api";
import { GanttView } from "./gantt-view";
import { resetSubtaskViewState } from "./use-subtask-expansion";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get, post: vi.fn() } },
}));
vi.mock("@/components/ui/toast", () => ({ toast: { add: vi.fn() } }));

const makeTask = (overrides: Partial<Task>): Task => ({
	id: "t1",
	project_id: "p1",
	title: "Alpha",
	task_number: 1,
	importance: 0,
	custom_fields: {},
	status_id: "s1",
	start_date: "2026-03-10T00:00:00Z",
	due_date: "2026-03-12T00:00:00Z",
	created_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
	assignment_mode: "manual",
	...overrides,
});

const alpha = makeTask({});
const beta = makeTask({
	id: "t2",
	project_id: "p2",
	title: "Beta",
	task_number: 7,
});

const PREFIXES: Record<string, string> = { p1: "WEB", p2: "API" };

function renderGantt(
	tasks: Task[],
	overrides: Partial<Parameters<typeof GanttView>[0]> = {},
) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={qc}>
			<GanttView
				viewKey="initiative:i1"
				tasks={tasks}
				statuses={[]}
				taskTypes={[]}
				columnBy="project"
				projects={[
					{ id: "p1", name: "Website" },
					{ id: "p2", name: "Platform" },
				]}
				nestByTaskProject
				taskIdPrefixOf={(task) => PREFIXES[task.project_id] ?? ""}
				hideContextMenu
				zoom="day"
				onTaskClick={vi.fn()}
				{...overrides}
			/>
		</QueryClientProvider>,
	);
}

const groupOf = (label: string) =>
	screen.getByText(label).closest("[data-gantt-group]") as HTMLElement;

const barOf = (title: string) =>
	screen
		.getByText(title)
		.closest("[draggable]")
		?.querySelector("[data-gantt-bar]") as HTMLElement | null;

describe("GanttView with several projects", () => {
	beforeEach(() => {
		get.mockReset();
		localStorage.clear();
		resetSubtaskViewState();
	});

	it("groups rows by project and labels each with its own prefix", () => {
		renderGantt([alpha, beta]);

		expect(groupOf("Website").textContent).toContain("WEB-1");
		expect(groupOf("Website").textContent).not.toContain("Beta");
		expect(groupOf("Platform").textContent).toContain("API-7");
	});

	it("loads a row's subtasks from that row's project", async () => {
		get.mockResolvedValue({
			data: {
				data: {
					items: [
						makeTask({ id: "c1", project_id: "p2", title: "Child task" }),
					],
					page_size: 50,
					next_cursor: null,
				},
			},
		});
		renderGantt([{ ...beta, subtask_count: 1, subtask_done_count: 0 }]);

		fireEvent.click(
			screen
				.getAllByRole("button")
				.find((b) => b.getAttribute("aria-expanded") !== null) as HTMLElement,
		);

		expect(await screen.findByText("Child task")).toBeTruthy();
		const urls = get.mock.calls.map(([url]) => String(url));
		expect(urls.some((u) => u.endsWith("/projects/p2/tasks"))).toBe(true);
		expect(urls.some((u) => u.includes("/projects/p1/"))).toBe(false);
	});

	it("only drags the rows the caller may reschedule, and names the row on save", async () => {
		const onRescheduleTask = vi.fn().mockResolvedValue({});
		renderGantt([alpha, beta], {
			canEdit: true,
			canRescheduleTask: (task) => task.project_id === "p2",
			onRescheduleTask,
		});

		// Two days to the right at the day zoom, on each bar.
		const drag = async (title: string) => {
			const bar = barOf(title);
			if (!bar) throw new Error(`no bar for ${title}`);
			fireEvent.pointerDown(bar, { button: 0, clientX: 0, pointerId: 1 });
			fireEvent.pointerMove(bar, { clientX: 64, pointerId: 1 });
			await act(async () => {
				fireEvent.pointerUp(bar, { clientX: 64, pointerId: 1 });
			});
		};

		await drag("Alpha");
		expect(onRescheduleTask).not.toHaveBeenCalled();

		await drag("Beta");
		expect(onRescheduleTask).toHaveBeenCalledWith(
			"t2",
			expect.anything(),
			expect.objectContaining({ project_id: "p2" }),
		);
	});
});
