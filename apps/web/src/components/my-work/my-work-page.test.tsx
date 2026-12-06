import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	listAssignedTasks: vi.fn(),
	listProjects: vi.fn(),
	listStatuses: vi.fn(),
}));

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({
		children,
		params,
		className,
	}: {
		children: ReactNode;
		params: { projectId: string; taskId: string };
		className?: string;
	}) => (
		<a
			href={`/projects/${params.projectId}/tasks/${params.taskId}`}
			className={className}
		>
			{children}
		</a>
	),
}));
vi.mock("@/lib/interaction-api", async () => {
	const actual = await vi.importActual<typeof import("@/lib/interaction-api")>(
		"@/lib/interaction-api",
	);
	const { infiniteQueryOptions } = await import("@tanstack/react-query");
	return {
		...actual,
		assignedTasksQueryOptions: () =>
			infiniteQueryOptions({
				queryKey: ["users", "me", "tasks"],
				queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
					api.listAssignedTasks(pageParam),
				initialPageParam: undefined as string | undefined,
				getNextPageParam: (last: { next_cursor?: string | null }) =>
					last.next_cursor ?? undefined,
			}),
	};
});
vi.mock("@/lib/project-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/project-api")>(
			"@/lib/project-api",
		);
	const { infiniteQueryOptions, queryOptions } = await import(
		"@tanstack/react-query"
	);
	return {
		...actual,
		projectsLookupInfiniteQueryOptions: () =>
			infiniteQueryOptions({
				queryKey: ["projects", "lookup-test"],
				queryFn: () => api.listProjects(),
				initialPageParam: undefined as string | undefined,
				getNextPageParam: () => undefined,
			}),
		taskStatusesQueryOptions: (projectId: string) =>
			queryOptions({
				queryKey: ["statuses-test", projectId],
				queryFn: () => api.listStatuses(projectId),
			}),
	};
});

import { MyWorkPage } from "./my-work-page";

const DAY = 24 * 60 * 60 * 1000;
function dueIn(days: number): string {
	const d = new Date(Date.now() + days * DAY);
	const pad = (n: number) => String(n).padStart(2, "0");
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T00:00:00Z`;
}
function task(
	id: string,
	projectId: string,
	number: number,
	due: number | null,
) {
	return {
		id,
		project_id: projectId,
		task_number: number,
		title: `Task ${id}`,
		status_id: `${projectId}-open`,
		importance: 0,
		due_date: due === null ? null : dueIn(due),
	};
}

function renderPage() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<MyWorkPage />
		</QueryClientProvider>,
	);
}

beforeEach(() => {
	vi.resetAllMocks();
	api.listProjects.mockResolvedValue({
		items: [
			{ id: "ops", name: "Operations", task_id_prefix: "OPS" },
			{ id: "mkt", name: "Marketing", task_id_prefix: "MKT" },
		],
	});
	api.listStatuses.mockImplementation(async (projectId: string) => [
		{ id: `${projectId}-open`, name: "In progress", color: "#00f" },
	]);
});
afterEach(cleanup);

describe("MyWorkPage", () => {
	it("groups every page of assigned tasks by due date, across projects", async () => {
		api.listAssignedTasks.mockImplementation(async (cursor?: string) =>
			cursor
				? { items: [task("late", "mkt", 7, -3)], next_cursor: null }
				: {
						items: [
							task("someday", "ops", 1, null),
							task("now", "ops", 2, 0),
							task("soon", "mkt", 3, 4),
							task("far", "ops", 4, 40),
						],
						next_cursor: "page-2",
					},
		);
		renderPage();

		// The second page is fetched without a "load more" click.
		const overdue = await screen.findByRole("region", { name: /overdue/i });
		expect(within(overdue).getByText("Task late")).toBeTruthy();
		expect(within(overdue).getByText("MKT-7")).toBeTruthy();
		expect(within(overdue).getByText("Marketing")).toBeTruthy();
		expect(within(overdue).getByText(/3 days overdue/i)).toBeTruthy();

		const sections = screen
			.getAllByRole("region")
			.map((s) => s.getAttribute("aria-labelledby"));
		expect(sections).toEqual([
			"my-work-overdue",
			"my-work-today",
			"my-work-thisWeek",
			"my-work-later",
			"my-work-noDate",
		]);
		expect(
			within(screen.getByRole("region", { name: /^today/i })).getByText(
				"Task now",
			),
		).toBeTruthy();
		const link = within(overdue).getByRole("link");
		expect(link.getAttribute("href")).toBe("/projects/mkt/tasks/late");
		expect(await within(overdue).findByText("In progress")).toBeTruthy();
	});

	it("filters by project and drops empty sections", async () => {
		api.listAssignedTasks.mockResolvedValue({
			items: [
				task("a", "ops", 1, -1),
				task("b", "mkt", 2, 0),
				task("c", "ops", 3, null),
			],
			next_cursor: null,
		});
		renderPage();
		await screen.findByText("Task a");

		await userEvent.click(screen.getByRole("tab", { name: /marketing/i }));
		expect(screen.queryByText("Task a")).toBeNull();
		expect(screen.getByText("Task b")).toBeTruthy();
		expect(
			screen
				.getAllByRole("region")
				.map((s) => s.getAttribute("aria-labelledby")),
		).toEqual(["my-work-today"]);

		await userEvent.click(screen.getByRole("tab", { name: /all projects/i }));
		expect(screen.getByText("Task a")).toBeTruthy();
	});

	it("says so when nothing is assigned", async () => {
		api.listAssignedTasks.mockResolvedValue({ items: [], next_cursor: null });
		renderPage();
		expect(await screen.findByText(/all caught up/i)).toBeTruthy();
		expect(screen.queryByRole("tablist")).toBeNull();
	});
});
