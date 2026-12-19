import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	cleanup,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	listProjectMembers: vi.fn(),
	bulkUpdateTasks: vi.fn(),
}));
// The real query options call listProjectMembers from inside their own
// module, where a mocked export would not be seen, so the options themselves
// are replaced with ones that call the spy.
vi.mock("@/lib/project-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/project-api")>(
			"@/lib/project-api",
		);
	const { infiniteQueryOptions } = await import("@tanstack/react-query");
	return {
		...actual,
		projectMembersInfiniteQueryOptions: (
			projectId: string,
			filters: Record<string, unknown> = {},
		) =>
			infiniteQueryOptions({
				queryKey: ["projects", projectId, "members", "cursor", filters],
				queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
					api.listProjectMembers(projectId, { ...filters, cursor: pageParam }),
				initialPageParam: undefined as string | undefined,
				getNextPageParam: (last: { next_cursor?: string | null }) =>
					last.next_cursor ?? undefined,
			}),
	};
});
vi.mock("@/lib/interaction-api", async (orig) => ({
	...(await orig<typeof import("@/lib/interaction-api")>()),
	bulkUpdateTasks: api.bulkUpdateTasks,
}));

import { toast } from "@/components/ui/toast";
import type { BulkUpdateResult, Task } from "@/lib/interaction-api";
import type { TaskStatus } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { BulkTaskProvider } from "./bulk-task-provider";

const statuses = [
	{ id: "s-todo", name: "Todo" },
	{ id: "s-done", name: "Done" },
] as unknown as TaskStatus[];

const task = (id: string): Task =>
	({ id, project_id: "p1", task_number: 1, title: id }) as Task;

function select(...ids: string[]) {
	useTaskSelectionStore.getState().add(ids.map(task));
}

/** A bulk update that changes every task it is given. */
const changesAll = async (
	_projectId: string,
	ids: string[],
): Promise<BulkUpdateResult> => ({ updated: ids.map(task), failed: [] });

function renderBar({ canDelete = true } = {}) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<BulkTaskProvider
				projectId="p1"
				taskIdPrefix="PRJ"
				canEdit
				canDelete={canDelete}
				scope="view-1"
				statuses={statuses}
				taskTypes={[]}
				sprints={[]}
				epics={[]}
				tasksListQueryKey={["projects", "p1", "tasks"]}
			>
				<div />
			</BulkTaskProvider>
		</QueryClientProvider>,
	);
}

const toolbar = () => screen.queryByRole("toolbar");
const openMenu = async (name: RegExp) =>
	userEvent.click(await screen.findByRole("button", { name }));
const pick = async (name: RegExp | string) =>
	userEvent.click(await screen.findByRole("menuitem", { name }));
const selectedIds = () => [...useTaskSelectionStore.getState().selected.keys()];

let toastAdd: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
	vi.resetAllMocks();
	useTaskSelectionStore.getState().setScope(null);
	api.listProjectMembers.mockResolvedValue({ items: [], next_cursor: null });
	api.bulkUpdateTasks.mockImplementation(changesAll);
	toastAdd = vi.spyOn(toast, "add");
});
afterEach(() => {
	cleanup();
	toastAdd.mockRestore();
});

describe("BulkActionBar", () => {
	it("offers delete only to someone who may delete tasks", async () => {
		renderBar({ canDelete: false });
		select("t1", "t2");
		await screen.findByRole("toolbar");
		expect(screen.getByRole("button", { name: /Status/ })).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /^Delete/ })).toBeNull();
		cleanup();

		renderBar();
		select("t1", "t2");
		expect(
			await screen.findByRole("button", { name: /^Delete/ }),
		).toBeInTheDocument();
	});

	it("renders nothing and loads no members while no task is selected", () => {
		renderBar();
		expect(toolbar()).toBeNull();
		expect(api.listProjectMembers).not.toHaveBeenCalled();
	});

	it("applies a status to every selected task and clears the selection when all succeed", async () => {
		renderBar();
		select("t1", "t2", "t3");
		expect((await screen.findByRole("toolbar")).textContent).toContain(
			"3 selected",
		);

		await openMenu(/Status/);
		await pick(/Done/);

		expect(api.bulkUpdateTasks).toHaveBeenCalledWith("p1", ["t1", "t2", "t3"], {
			status_id: "s-done",
		});
		await waitFor(() => expect(toolbar()).toBeNull());
		expect(toastAdd).toHaveBeenCalledWith(
			expect.objectContaining({ type: "success", title: "Updated 3 tasks" }),
		);
	});

	it("keeps the refused tasks selected and says how many failed and why", async () => {
		api.bulkUpdateTasks.mockResolvedValue({
			updated: [task("t1"), task("t3")],
			failed: [{ task_id: "t2", error_code: "CONFLICT", error: "blocked" }],
		});
		renderBar();
		select("t1", "t2", "t3");

		await openMenu(/Status/);
		await pick(/Done/);

		await waitFor(() =>
			expect(toastAdd).toHaveBeenCalledWith(
				expect.objectContaining({
					type: "error",
					title: "Updated 2 of 3 tasks",
					description: "PRJ-1: blocked",
				}),
			),
		);
		expect(selectedIds()).toEqual(["t2"]);
		expect(toolbar()?.textContent).toContain("1 selected");
	});

	it("waits for the result: controls are disabled while the change is in flight", async () => {
		let finish: (r: BulkUpdateResult) => void = () => {};
		api.bulkUpdateTasks.mockImplementation(
			() =>
				new Promise<BulkUpdateResult>((resolve) => {
					finish = resolve;
				}),
		);
		renderBar();
		select("t1");

		await openMenu(/Status/);
		await pick(/Done/);

		await waitFor(() =>
			expect(toolbar()?.getAttribute("aria-busy")).toBe("true"),
		);
		expect(screen.getByRole("button", { name: /Priority/ })).toBeDisabled();
		expect(selectedIds()).toEqual(["t1"]);
		finish({ updated: [task("t1")], failed: [] });
		await waitFor(() => expect(toolbar()).toBeNull());
	});

	it("sets priority from the level picked, and a due date as a calendar date", async () => {
		renderBar();
		select("t1");
		await openMenu(/Priority/);
		await pick("High");
		expect(api.bulkUpdateTasks).toHaveBeenLastCalledWith("p1", ["t1"], {
			importance: 75,
		});
		await waitFor(() => expect(toolbar()).toBeNull());

		select("t2");
		await openMenu(/Due date/);
		const day = (await screen.findAllByRole("button")).find(
			(b) => b.textContent === "15",
		);
		if (!day) throw new Error("no day 15 in the calendar");
		await userEvent.click(day);
		const [, , changes] = api.bulkUpdateTasks.mock.lastCall ?? [];
		expect(changes.due_date).toMatch(/^\d{4}-\d{2}-15T00:00:00Z$/);
		await waitFor(() => expect(toolbar()).toBeNull());

		select("t3");
		await openMenu(/Due date/);
		await userEvent.click(
			await screen.findByRole("button", { name: /Clear due date/ }),
		);
		expect(api.bulkUpdateTasks).toHaveBeenLastCalledWith("p1", ["t3"], {
			due_date: null,
		});
	});

	it("offers people only, and adds or replaces assignees", async () => {
		api.listProjectMembers.mockResolvedValue({
			items: [{ id: "m-ana", full_name: "Ana", username: "ana" }],
			next_cursor: null,
		});
		renderBar();
		select("t1", "t2");

		await openMenu(/Assignee/);
		await pick("Ana");
		// Asked for people only, in this project.
		expect(api.listProjectMembers.mock.calls[0][0]).toBe("p1");
		expect(api.listProjectMembers.mock.calls[0][1]).toMatchObject({
			memberType: "human",
		});
		expect(api.bulkUpdateTasks).toHaveBeenLastCalledWith("p1", ["t1", "t2"], {
			add_assignee_ids: ["m-ana"],
		});
		await waitFor(() => expect(toolbar()).toBeNull());

		select("t3");
		await openMenu(/Assignee/);
		await userEvent.click(
			await screen.findByRole("button", { name: "Replace" }),
		);
		await pick("Ana");
		expect(api.bulkUpdateTasks).toHaveBeenLastCalledWith("p1", ["t3"], {
			assignee_ids: ["m-ana"],
		});
		await waitFor(() => expect(toolbar()).toBeNull());

		select("t4");
		await openMenu(/Assignee/);
		await userEvent.click(
			await screen.findByRole("button", { name: "Replace" }),
		);
		await pick(/Unassign all/);
		expect(api.bulkUpdateTasks).toHaveBeenLastCalledWith("p1", ["t4"], {
			assignee_ids: [],
		});
	});

	it("clears the selection on Escape and with the close button, changing nothing", async () => {
		renderBar();
		select("t1");
		await screen.findByRole("toolbar");
		fireEvent.keyDown(window, { key: "Escape" });
		expect(selectedIds()).toEqual([]);

		select("t2");
		await userEvent.click(
			await screen.findByRole("button", { name: /Clear selection/ }),
		);
		expect(selectedIds()).toEqual([]);
		expect(api.bulkUpdateTasks).not.toHaveBeenCalled();
	});
});
