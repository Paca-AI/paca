import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	getTaskView,
	listAllTasks,
	type Task,
	type TaskViewOptions,
} from "@/lib/interaction-api";
import { useTaskView } from "./use-task-view";

vi.mock("@/lib/interaction-api", () => ({
	MAX_VIEW_CELL_LIMIT: 1000,
	getTaskView: vi.fn(),
	listAllTasks: vi.fn(),
}));

const task = (id: string) => ({ id }) as Task;

const view = {
	columns: [{ key: "todo", total: 3 }],
	swimlanes: [],
	cells: [
		{
			column: "todo",
			swimlane: "2",
			items: [task("a")],
			total: 2,
			next_cursor: "next",
		},
		{
			column: "todo",
			swimlane: "0",
			items: [task("b")],
			total: 1,
			next_cursor: null,
		},
	],
	truncated: false,
};

const options: TaskViewOptions = {
	columnBy: "status",
	swimlaneBy: "importance",
	limit: 1,
};

function render() {
	const client = new QueryClient();
	const wrapper = ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
	const hook = renderHook(
		() =>
			useTaskView({
				projectId: "p",
				options,
				pageSize: 20,
				enabled: true,
			}),
		{ wrapper },
	);
	return { client, ...hook };
}

describe("useTaskView", () => {
	beforeEach(() => {
		vi.mocked(getTaskView).mockReset().mockResolvedValue(view);
		vi.mocked(listAllTasks)
			.mockReset()
			.mockResolvedValue({
				items: [task("c")],
				page_size: 20,
				next_cursor: null,
			});
	});

	it("loads every column and swimlane in one request", async () => {
		const { result } = render();
		await waitFor(() => expect(result.current.tasks).toHaveLength(2));
		expect(getTaskView).toHaveBeenCalledTimes(1);

		const { todo, done } = result.current.paginationFor(["todo", "done"]);
		expect(todo.totalCount).toBe(3);
		expect(todo.lanes?.["2"].hasMore).toBe(true);
		expect(todo.lanes?.["0"].hasMore).toBe(false);
		expect(done.totalCount).toBe(0);
	});

	it("asks for no more of a cell than the API returns", async () => {
		vi.mocked(listAllTasks).mockResolvedValue({
			items: Array.from({ length: 1100 }, (_, i) => task(`t${i}`)),
			page_size: 20,
			next_cursor: null,
		});
		const { result, client } = render();
		await waitFor(() => expect(result.current.tasks).toHaveLength(2));

		act(() =>
			result.current.paginationFor(["todo"]).todo.lanes?.["2"].onLoadMore(),
		);
		await waitFor(() => expect(result.current.tasks).toHaveLength(1102));

		await act(() => client.refetchQueries());
		expect(vi.mocked(getTaskView).mock.lastCall?.[2]).toEqual([
			{ column: "todo", swimlane: "2", limit: 1000 },
		]);
	});

	it("pages one cell, and keeps its depth on a refetch", async () => {
		const { result, client } = render();
		await waitFor(() => expect(result.current.tasks).toHaveLength(2));

		act(() =>
			result.current.paginationFor(["todo"]).todo.lanes?.["2"].onLoadMore(),
		);

		await waitFor(() =>
			expect(result.current.tasks.map((t) => t.id)).toEqual(["a", "c", "b"]),
		);
		expect(listAllTasks).toHaveBeenCalledWith("p", {
			groupBy: "status",
			groupKey: "todo",
			swimlaneBy: "importance",
			swimlaneKey: "2",
			pageSize: 20,
			cursor: "next",
		});

		await act(() => client.refetchQueries());
		expect(vi.mocked(getTaskView).mock.lastCall?.[2]).toEqual([
			{ column: "todo", swimlane: "2", limit: 2 },
		]);
	});
});
