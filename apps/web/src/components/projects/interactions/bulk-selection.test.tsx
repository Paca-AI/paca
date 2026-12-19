import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	bulkDeleteTasks,
	bulkUpdateTasks,
	type Task,
} from "@/lib/interaction-api";
import type { TaskStatus } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { BulkTaskProvider } from "./bulk-task-provider";
import { TaskCard } from "./task-card";
import { SELECTION_ROOT_ATTR } from "./task-selection";

vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: () => false }));
vi.mock("@/lib/shortcuts/keymap", async (orig) => ({
	...(await orig<typeof import("@/lib/shortcuts/keymap")>()),
	isMacPlatform: () => false,
}));
vi.mock("@/lib/interaction-api", async (orig) => ({
	...(await orig<typeof import("@/lib/interaction-api")>()),
	bulkUpdateTasks: vi.fn(),
	bulkDeleteTasks: vi.fn(),
}));

const makeTask = (id: string, n: number): Task =>
	({
		id,
		project_id: "proj-1",
		title: `Task ${id}`,
		task_number: n,
		sprint_id: null,
		status_id: "todo",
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
	}) as Task;

const statuses = [
	{ id: "todo", name: "To do", color: "#999" },
	{ id: "done", name: "Done", color: "#0a0" },
] as TaskStatus[];

const tasks = [makeTask("a", 1), makeTask("b", 2), makeTask("c", 3)];

function renderBoard(
	onOpen = vi.fn(),
	{
		items = tasks,
		epicTypeId,
		epics = [],
	}: { items?: Task[]; epicTypeId?: string; epics?: Task[] } = {},
) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	const Wrapper = ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={qc}>{children}</QueryClientProvider>
	);
	render(
		<Wrapper>
			<div {...{ [SELECTION_ROOT_ATTR]: "" }}>
				<BulkTaskProvider
					projectId="proj-1"
					taskIdPrefix="PRJ"
					canEdit
					canDelete
					scope="board-1"
					statuses={statuses}
					taskTypes={[]}
					epicTypeId={epicTypeId}
					sprints={[]}
					epics={epics}
					tasksListQueryKey={["projects", "proj-1", "tasks"]}
				>
					{items.map((task) => (
						<TaskCard
							key={task.id}
							task={task}
							taskIdPrefix="PRJ"
							statuses={statuses}
							taskTypes={[]}
							canEdit
							onClick={() => onOpen(task.id)}
						/>
					))}
				</BulkTaskProvider>
			</div>
		</Wrapper>,
	);
	return { onOpen };
}

const card = (title: string) =>
	screen.getByText(title).closest("[data-task-id]") as HTMLElement;
const selectedIds = () => [...useTaskSelectionStore.getState().selected.keys()];

describe("bulk selection on the board", () => {
	beforeEach(() => {
		vi.mocked(bulkUpdateTasks).mockReset();
		vi.mocked(bulkDeleteTasks).mockReset();
	});
	afterEach(() => useTaskSelectionStore.getState().setScope(null));

	it("Ctrl-click toggles, Shift-click selects a range, a plain click opens", () => {
		const { onOpen } = renderBoard();

		fireEvent.click(card("Task a"), { ctrlKey: true });
		expect(selectedIds()).toEqual(["a"]);
		fireEvent.click(card("Task c"), { shiftKey: true });
		expect(selectedIds().sort()).toEqual(["a", "b", "c"]);
		expect(onOpen).not.toHaveBeenCalled();

		fireEvent.click(card("Task b"));
		expect(onOpen).toHaveBeenCalledWith("b");

		fireEvent.click(card("Task b"), { ctrlKey: true });
		expect(selectedIds().sort()).toEqual(["a", "c"]);
	});

	it("the checkbox selects without opening the task", () => {
		const { onOpen } = renderBoard();
		fireEvent.click(screen.getByRole("checkbox", { name: "Select Task b" }));
		expect(selectedIds()).toEqual(["b"]);
		expect(onOpen).not.toHaveBeenCalled();
	});

	it("applies a status from the bar to every selected task", async () => {
		vi.mocked(bulkUpdateTasks).mockResolvedValue({
			updated: [
				{ ...tasks[0], status_id: "done" },
				{ ...tasks[2], status_id: "done" },
			],
			failed: [],
		});
		renderBoard();
		fireEvent.click(card("Task a"), { ctrlKey: true });
		fireEvent.click(card("Task c"), { ctrlKey: true });

		expect(screen.getByRole("toolbar")).toHaveTextContent("2 selected");
		fireEvent.click(screen.getByRole("button", { name: /Status/ }));
		fireEvent.click(await screen.findByRole("menuitem", { name: /Done/ }));

		await waitFor(() =>
			expect(bulkUpdateTasks).toHaveBeenCalledWith("proj-1", ["a", "c"], {
				status_id: "done",
			}),
		);
		// Every task changed, so the selection is cleared.
		await waitFor(() => expect(selectedIds()).toEqual([]));
	});

	it("deletes the selection after confirming, and drops deleted tasks from it", async () => {
		vi.mocked(bulkDeleteTasks).mockResolvedValue({
			deleted: ["a"],
			failed: [
				{
					task_id: "b",
					error_code: "FORBIDDEN",
					error: "insufficient permissions",
				},
			],
		});
		renderBoard();
		fireEvent.click(card("Task a"), { ctrlKey: true });
		fireEvent.click(card("Task b"), { shiftKey: true });

		fireEvent.click(screen.getByRole("button", { name: /^Delete$/ }));
		fireEvent.click(
			await screen.findByRole("button", { name: "Delete 2 tasks" }),
		);

		await waitFor(() =>
			expect(bulkDeleteTasks).toHaveBeenCalledWith("proj-1", ["a", "b"]),
		);
		await waitFor(() => expect(selectedIds()).toEqual(["b"]));
	});

	describe("epic", () => {
		const epicType = "type-epic";
		const roadmap = {
			...makeTask("roadmap", 9),
			title: "Roadmap",
			task_type_id: epicType,
		};
		const epicTask = {
			...makeTask("e", 4),
			title: "Task e",
			task_type_id: epicType,
		};
		const renderWithEpics = () => {
			vi.mocked(bulkUpdateTasks).mockResolvedValue({ updated: [], failed: [] });
			// The view can create no epics (taskTypes is empty), as in Table and
			// Board: the epic type still comes from the project's full list.
			renderBoard(vi.fn(), {
				items: [tasks[0], epicTask],
				epicTypeId: epicType,
				epics: [roadmap],
			});
			fireEvent.click(card("Task a"), { ctrlKey: true });
			fireEvent.click(card("Task e"), { ctrlKey: true });
			fireEvent.click(screen.getByRole("button", { name: "Epic" }));
		};

		it("setting an epic leaves the selected epics out", async () => {
			renderWithEpics();
			fireEvent.click(await screen.findByRole("menuitem", { name: /Roadmap/ }));
			await waitFor(() =>
				expect(bulkUpdateTasks).toHaveBeenCalledWith("proj-1", ["a"], {
					parent_task_id: "roadmap",
				}),
			);
		});

		it("clearing the epic applies to epics too", async () => {
			renderWithEpics();
			fireEvent.click(await screen.findByRole("menuitem", { name: "No epic" }));
			await waitFor(() =>
				expect(bulkUpdateTasks).toHaveBeenCalledWith("proj-1", ["a", "e"], {
					parent_task_id: null,
				}),
			);
		});
	});

	it("Escape clears the selection", () => {
		renderBoard();
		fireEvent.click(card("Task a"), { ctrlKey: true });
		fireEvent.keyDown(window, { key: "Escape" });
		expect(selectedIds()).toEqual([]);
	});
});
