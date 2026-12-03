import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
	deleteTaskLink,
	listTaskLinks,
	type TaskLink,
} from "@/lib/interaction-api";
import type { TaskType } from "@/lib/project-api";
import { TaskLinksSection } from "./task-links-section";

vi.mock("@/lib/interaction-api", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@/lib/interaction-api")>();
	return {
		...actual,
		listTaskLinks: vi.fn(),
		deleteTaskLink: vi.fn(),
		// The real options close over the real listTaskLinks, so swap the queryFn.
		taskLinksQueryOptions: (projectId: string, taskId: string) => ({
			...actual.taskLinksQueryOptions(projectId, taskId),
			queryFn: () => listTaskLinks(projectId, taskId),
		}),
	};
});

const link: TaskLink = {
	id: "link-1",
	source_task_id: "t1",
	target_task_id: "t2",
	link_type: "blocks",
	display_link_type: "is_blocked_by",
	linked_task: {
		id: "t2",
		task_number: 7,
		title: "Ship the API",
		status_id: "s1",
		importance: 0,
		assignee_ids: [],
	},
	created_at: "2026-01-01T00:00:00.000Z",
};

function renderSection(
	props: {
		canEdit?: boolean;
		normalTaskTypes?: TaskType[];
		onNavigateToTask?: (id: string) => void;
	} = {},
) {
	const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	return render(
		<QueryClientProvider client={qc}>
			<TaskLinksSection
				projectId="p1"
				taskId="t1"
				taskIdPrefix="PRJ"
				statuses={[]}
				{...props}
			/>
		</QueryClientProvider>,
	);
}

describe("TaskLinksSection", () => {
	beforeEach(() => {
		vi.mocked(listTaskLinks).mockResolvedValue({
			items: [link],
			page_size: 30,
			next_cursor: null,
			total_count: 1,
		});
		vi.mocked(deleteTaskLink).mockReset().mockResolvedValue(undefined);
	});

	it("lists a linked task under its relationship and opens it on click", async () => {
		const onNavigateToTask = vi.fn();
		renderSection({ onNavigateToTask });

		await userEvent.click(await screen.findByText("Ship the API"));

		expect(screen.getByText("is blocked by")).toBeInTheDocument();
		expect(screen.getByText("PRJ-7")).toBeInTheDocument();
		expect(onNavigateToTask).toHaveBeenCalledWith("t2");
	});

	it("opens a linked task from the keyboard", async () => {
		const onNavigateToTask = vi.fn();
		renderSection({ onNavigateToTask });

		(await screen.findByRole("button", { name: "Ship the API" })).focus();
		await userEvent.keyboard("{Enter}");

		expect(onNavigateToTask).toHaveBeenCalledExactlyOnceWith("t2");
	});

	it("lets an untyped linked task be given a normal type", async () => {
		renderSection({
			normalTaskTypes: [{ id: "y1", name: "Chore" } as TaskType],
		});

		await userEvent.click(
			await screen.findByRole("button", { name: "No Type" }),
		);

		expect(await screen.findByText("Chore")).toBeInTheDocument();
	});

	it("removes a link without opening the task", async () => {
		const onNavigateToTask = vi.fn();
		renderSection({ onNavigateToTask });

		await userEvent.click(
			await screen.findByRole("button", { name: "Remove link" }),
		);

		expect(deleteTaskLink).toHaveBeenCalledWith("p1", "t1", "link-1");
		expect(onNavigateToTask).not.toHaveBeenCalled();
	});

	it("offers no add or remove controls when read-only", async () => {
		renderSection({ canEdit: false });

		await screen.findByText("Ship the API");

		expect(
			screen.queryByRole("button", { name: "Remove link" }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Add link" }),
		).not.toBeInTheDocument();
	});
});
