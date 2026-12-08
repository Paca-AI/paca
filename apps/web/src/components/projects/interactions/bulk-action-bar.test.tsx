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
	showErrorToast: vi.fn(),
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
vi.mock("@/lib/notify", () => ({ showErrorToast: api.showErrorToast }));

import type { TaskStatus } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { BulkActionBar, type BulkUpdateFailure } from "./bulk-action-bar";

const statuses = [
	{ id: "s-todo", name: "Todo" },
	{ id: "s-done", name: "Done" },
] as unknown as TaskStatus[];

function select(...ids: string[]) {
	const store = useTaskSelectionStore.getState();
	store.setEnabled(true);
	for (const id of ids) store.toggle(id);
}

function renderBar(
	onBulkUpdate = vi.fn(async (): Promise<BulkUpdateFailure[]> => []),
) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<BulkActionBar
				projectId="p1"
				statuses={statuses}
				onBulkUpdate={onBulkUpdate}
			/>
		</QueryClientProvider>,
	);
	return onBulkUpdate;
}

beforeEach(() => {
	vi.resetAllMocks();
	useTaskSelectionStore.getState().setEnabled(false);
	api.listProjectMembers.mockResolvedValue({ items: [], next_cursor: null });
});
afterEach(cleanup);

describe("task selection store", () => {
	it("toggles ids, replaces the selection and forgets everything when disabled", () => {
		select("a", "b");
		expect(useTaskSelectionStore.getState().count).toBe(2);
		useTaskSelectionStore.getState().toggle("a");
		expect(useTaskSelectionStore.getState().selected).toEqual({ b: true });
		useTaskSelectionStore.getState().setSelected(["x", "y", "x"]);
		expect(useTaskSelectionStore.getState()).toMatchObject({
			selected: { x: true, y: true },
			count: 2,
		});
		useTaskSelectionStore.getState().setEnabled(false);
		expect(useTaskSelectionStore.getState()).toMatchObject({
			enabled: false,
			count: 0,
			selected: {},
		});
	});
});

describe("BulkActionBar", () => {
	it("renders nothing and loads no members while no row is ticked", () => {
		renderBar();
		expect(screen.queryByRole("toolbar")).toBeNull();
		expect(api.listProjectMembers).not.toHaveBeenCalled();
	});

	it("applies a status to every ticked task and clears the selection when all succeed", async () => {
		select("t1", "t2", "t3");
		const onBulkUpdate = renderBar();
		expect(screen.getByRole("toolbar").textContent).toContain("3 selected");

		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set status/i }),
			"Done",
		);

		expect(onBulkUpdate).toHaveBeenCalledWith(["t1", "t2", "t3"], {
			status_id: "s-done",
		});
		await waitFor(() => expect(screen.queryByRole("toolbar")).toBeNull());
		expect(api.showErrorToast).not.toHaveBeenCalled();
	});

	it("keeps the refused tasks ticked and says how many failed and why", async () => {
		const refusal = new Error("blocked");
		select("t1", "t2", "t3");
		renderBar(vi.fn(async () => [{ taskId: "t2", error: refusal }]));

		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set status/i }),
			"Done",
		);

		await waitFor(() => expect(api.showErrorToast).toHaveBeenCalled());
		expect(api.showErrorToast).toHaveBeenCalledWith({
			title: "1 of 3 could not be changed",
			error: refusal,
		});
		expect(useTaskSelectionStore.getState().selected).toEqual({ t2: true });
		expect(screen.getByRole("toolbar").textContent).toContain("1 selected");
	});

	it("waits for the result: controls are disabled while the change is in flight", async () => {
		let finish: (f: BulkUpdateFailure[]) => void = () => {};
		select("t1");
		renderBar(
			vi.fn(
				() =>
					new Promise<BulkUpdateFailure[]>((resolve) => {
						finish = resolve;
					}),
			),
		);
		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set status/i }),
			"Done",
		);
		expect(screen.getByRole("toolbar").getAttribute("aria-busy")).toBe("true");
		expect(
			(
				screen.getByRole("combobox", {
					name: /set importance/i,
				}) as HTMLSelectElement
			).disabled,
		).toBe(true);
		expect(useTaskSelectionStore.getState().count).toBe(1);
		finish([]);
		await waitFor(() => expect(screen.queryByRole("toolbar")).toBeNull());
	});

	it("sets importance from the level picked and a due date as a calendar date", async () => {
		select("t1");
		const onBulkUpdate = renderBar();
		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set importance/i }),
			"High",
		);
		expect(onBulkUpdate).toHaveBeenLastCalledWith(["t1"], { importance: 75 });
		await waitFor(() => expect(screen.queryByRole("toolbar")).toBeNull());

		select("t2");
		fireEvent.change(await screen.findByLabelText(/due date/i), {
			target: { value: "2026-12-15" },
		});
		expect(onBulkUpdate).toHaveBeenLastCalledWith(["t2"], {
			due_date: "2026-12-15T00:00:00Z",
		});
		await waitFor(() => expect(screen.queryByRole("toolbar")).toBeNull());

		select("t3");
		await userEvent.click(
			await screen.findByRole("button", { name: /clear due date/i }),
		);
		expect(onBulkUpdate).toHaveBeenLastCalledWith(["t3"], { due_date: null });
	});

	it("offers the whole project team under Assign to, across pages, people only", async () => {
		api.listProjectMembers.mockImplementation(
			async (_projectId: string, opts: { cursor?: string }) =>
				opts.cursor
					? {
							items: [{ id: "m-gio", full_name: "", username: "gio" }],
							next_cursor: null,
						}
					: {
							items: [{ id: "m-ana", full_name: "Ana", username: "ana" }],
							next_cursor: "page-2",
						},
		);
		select("t1", "t2");
		const onBulkUpdate = renderBar();
		const assign = screen.getByRole("combobox", { name: /assign to/i });
		await waitFor(() =>
			expect(
				Array.from(assign.querySelectorAll("option")).map((o) => o.textContent),
			).toEqual(["Assign to…", "Unassigned", "Ana", "gio"]),
		);
		// Asked for people only, in this project.
		expect(api.listProjectMembers.mock.calls[0][0]).toBe("p1");
		expect(api.listProjectMembers.mock.calls[0][1]).toMatchObject({
			memberType: "human",
		});

		await userEvent.selectOptions(assign, "Ana");
		expect(onBulkUpdate).toHaveBeenLastCalledWith(["t1", "t2"], {
			assignee_ids: ["m-ana"],
		});
		await waitFor(() => expect(screen.queryByRole("toolbar")).toBeNull());

		select("t3");
		await userEvent.selectOptions(
			await screen.findByRole("combobox", { name: /assign to/i }),
			"Unassigned",
		);
		expect(onBulkUpdate).toHaveBeenLastCalledWith(["t3"], { assignee_ids: [] });
	});

	it("says when the team list is incomplete and retries when the list is opened again", async () => {
		api.listProjectMembers
			.mockRejectedValueOnce(new Error("offline"))
			.mockResolvedValue({
				items: [{ id: "m-ana", full_name: "Ana", username: "ana" }],
				next_cursor: null,
			});
		select("t1");
		renderBar();
		const assign = screen.getByRole("combobox", { name: /assign to/i });
		const labels = () =>
			Array.from(assign.querySelectorAll("option")).map((o) => o.textContent);
		await waitFor(() =>
			expect(labels()).toEqual([
				"Assign to…",
				"Unassigned",
				"Not everyone could be loaded",
			]),
		);
		const notice = assign.querySelector(
			"option:last-child",
		) as HTMLOptionElement;
		expect(notice.disabled).toBe(true);

		fireEvent.focus(assign);
		await waitFor(() =>
			expect(labels()).toEqual(["Assign to…", "Unassigned", "Ana"]),
		);
	});

	it("clears the selection on Escape and with the close button, changing nothing", async () => {
		select("t1");
		const onBulkUpdate = renderBar();
		await userEvent.keyboard("{Escape}");
		expect(useTaskSelectionStore.getState().count).toBe(0);

		select("t2");
		await userEvent.click(
			await screen.findByRole("button", { name: /clear selection/i }),
		);
		expect(useTaskSelectionStore.getState().count).toBe(0);
		expect(onBulkUpdate).not.toHaveBeenCalled();
	});
});
