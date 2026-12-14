import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Initiative } from "@/lib/initiative-api";
import { WorkList } from "./work-list";

const del = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: vi.fn(), delete: del } },
}));

const initiative = {
	id: "i1",
	status: "active",
	start_date: null,
	target_date: null,
	work: {
		total: 0,
		done: 0,
		partial: false,
		projects: [
			{
				project_id: "p1",
				name: "Website",
				task_id_prefix: "WEB",
				total: 0,
				done: 0,
			},
		],
	},
} as unknown as Initiative;

function renderList() {
	return render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkList
				initiative={initiative}
				tasks={[]}
				canWrite
				onAddWork={() => {}}
			/>
		</QueryClientProvider>,
	);
}

describe("WorkList: removing a project", () => {
	beforeEach(() => {
		del.mockReset().mockResolvedValue({});
	});

	it("asks first, and removes nothing when cancelled", () => {
		renderList();
		fireEvent.click(screen.getByRole("button", { name: "Remove Website" }));
		expect(
			screen.getByText("Remove Website from this initiative?"),
		).toBeTruthy();
		fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
		expect(del).not.toHaveBeenCalled();
	});

	it("removes the project once confirmed", async () => {
		renderList();
		fireEvent.click(screen.getByRole("button", { name: "Remove Website" }));
		fireEvent.click(screen.getByRole("button", { name: "Remove" }));
		await waitFor(() =>
			expect(del).toHaveBeenCalledWith("/initiatives/i1/projects/p1"),
		);
	});
});
