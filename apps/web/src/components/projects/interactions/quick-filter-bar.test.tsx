import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const team = vi.hoisted(() => ({
	members: [] as { id: string; username: string; full_name: string }[],
	total: 0,
}));

vi.mock("@/hooks/use-member-search", () => ({
	useMemberSearch: () => ({
		members: team.members,
		query: "",
		onQueryChange: () => {},
		hasMore: false,
		isLoadingMore: false,
		onLoadMore: () => {},
	}),
}));

vi.mock("@/lib/project-api", async (original) => ({
	...(await original<typeof import("@/lib/project-api")>()),
	projectMemberTotalQueryOptions: () => ({
		queryKey: ["member-total", team.total],
		queryFn: async () => team.total,
	}),
}));

import type { TaskStatus, TaskType } from "@/lib/project-api";
import { QuickFilterBar } from "./quick-filter-bar";
import { EMPTY_QUICK_FILTERS, type QuickFilters } from "./quick-filters";

const stamp = { created_at: "2026-01-01", updated_at: "2026-01-01" };

const taskTypes: TaskType[] = [
	{ id: "t-story", project_id: "p1", name: "Story", ...stamp },
	{ id: "t-bug", project_id: "p1", name: "Bug", ...stamp },
];

const statuses: TaskStatus[] = [
	{
		id: "s-todo",
		project_id: "p1",
		name: "To do",
		position: 1,
		category: "todo",
		...stamp,
	},
	{
		id: "s-done",
		project_id: "p1",
		name: "Done",
		position: 2,
		category: "done",
		...stamp,
	},
];

function renderBar(
	overrides: Partial<Parameters<typeof QuickFilterBar>[0]> = {},
) {
	const onChange = vi.fn();
	const onClear = vi.fn();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<QuickFilterBar
				projectId="p1"
				filters={EMPTY_QUICK_FILTERS}
				onChange={onChange}
				onClear={onClear}
				showAssignees
				taskTypes={taskTypes}
				statuses={statuses}
				{...overrides}
			/>
		</QueryClientProvider>,
	);
	return { onChange, onClear };
}

const withFilters = (patch: Partial<QuickFilters>): QuickFilters => ({
	...EMPTY_QUICK_FILTERS,
	...patch,
});

const member = (n: number) => ({
	id: `m${n}`,
	username: `user${n}`,
	full_name: `Member ${n}`,
});

describe("QuickFilterBar", () => {
	beforeEach(() => {
		team.members = [
			{ id: "m1", username: "ana", full_name: "Ana Ruiz" },
			{ id: "m2", username: "leo", full_name: "Leo Paz" },
		];
		team.total = 2;
	});

	it("filters on tasks assigned to nobody", () => {
		const { onChange } = renderBar({
			filters: withFilters({ assigneeIds: ["m1"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: "Unassigned" }));
		expect(onChange).toHaveBeenCalledWith({
			assigneeIds: ["m1", "unassigned"],
		});
	});

	it("shows every member of a team of up to five, with no overflow button", () => {
		team.members = [1, 2, 3, 4, 5].map(member);
		team.total = 5;
		renderBar();
		expect(screen.getAllByRole("button", { name: /^Filter by/ })).toHaveLength(
			5,
		);
		expect(
			screen.queryByRole("button", { name: /more$/ }),
		).not.toBeInTheDocument();
	});

	it("shows five avatars of a larger team and the rest behind a +N button", async () => {
		team.members = [1, 2, 3, 4, 5, 6, 7, 8].map(member);
		team.total = 12;
		const { onChange } = renderBar();
		expect(screen.getAllByRole("button", { name: /^Filter by/ })).toHaveLength(
			5,
		);
		const more = await screen.findByRole("button", { name: "Show 7 more" });
		expect(more).toHaveTextContent("+7");
		fireEvent.click(more);
		fireEvent.click(await screen.findByText("Member 8"));
		expect(onChange).toHaveBeenCalledWith({ assigneeIds: ["m8"] });
	});

	it("brings a selected member from the list into the strip", () => {
		team.members = [1, 2, 3, 4, 5, 6, 7, 8].map(member);
		team.total = 8;
		renderBar({ filters: withFilters({ assigneeIds: ["m2", "m8"] }) });
		const names = screen
			.getAllByRole("button", { name: /^Filter by/ })
			.map((b) => b.getAttribute("aria-label"));
		expect(names).toEqual([
			"Filter by Member 1",
			"Filter by Member 2",
			"Filter by Member 3",
			"Filter by Member 4",
			"Filter by Member 8",
		]);
	});

	it("offers assignees, types and statuses", () => {
		renderBar();
		expect(
			screen.getByRole("button", { name: "Filter by Ana Ruiz" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Type" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Status" })).toBeInTheDocument();
	});

	it("names an assignee in a tooltip when their avatar is hovered or focused", async () => {
		renderBar();
		fireEvent.focus(screen.getByRole("button", { name: "Filter by Ana Ruiz" }));
		expect(await screen.findByText("Ana Ruiz")).toBeInTheDocument();
	});

	it("toggles an assignee from the avatar strip", () => {
		const { onChange } = renderBar({
			filters: withFilters({ assigneeIds: ["m1"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: "Filter by Leo Paz" }));
		expect(onChange).toHaveBeenCalledWith({ assigneeIds: ["m1", "m2"] });
		fireEvent.click(screen.getByRole("button", { name: "Filter by Ana Ruiz" }));
		expect(onChange).toHaveBeenLastCalledWith({ assigneeIds: [] });
	});

	it("adds a type picked from its menu", async () => {
		const { onChange } = renderBar();
		fireEvent.click(screen.getByRole("button", { name: "Type" }));
		fireEvent.click(
			await screen.findByRole("menuitemcheckbox", { name: "Bug" }),
		);
		expect(onChange).toHaveBeenCalledWith({ taskTypeIds: ["t-bug"] });
	});

	it("removes a status that was already picked", async () => {
		const { onChange } = renderBar({
			filters: withFilters({ statusIds: ["s-todo", "s-done"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Status/ }));
		const done = await screen.findByRole("menuitemcheckbox", { name: "Done" });
		expect(done).toHaveAttribute("aria-checked", "true");
		fireEvent.click(done);
		expect(onChange).toHaveBeenCalledWith({ statusIds: ["s-todo"] });
	});

	it("shows how many values a menu has picked", () => {
		renderBar({ filters: withFilters({ statusIds: ["s-todo", "s-done"] }) });
		expect(screen.getByRole("button", { name: /^Status/ })).toHaveTextContent(
			"Status2",
		);
	});

	it("clears every filter at once, and only offers that while one is on", () => {
		const { onClear } = renderBar({
			filters: withFilters({ taskTypeIds: ["t-bug"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
		expect(onClear).toHaveBeenCalledTimes(1);
	});

	it("has no clear button while no filter is on", () => {
		renderBar();
		expect(
			screen.queryByRole("button", { name: "Clear filters" }),
		).not.toBeInTheDocument();
	});

	it("offers the epics, with an entry for tasks under no epic", async () => {
		const { onChange } = renderBar({
			epics: [
				{ id: "e1", title: "Checkout redesign" },
				{ id: "e2", title: "Search improvements" },
			],
			filters: withFilters({ epicIds: ["e1"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Epic/ }));
		expect(
			await screen.findByRole("menuitemcheckbox", {
				name: "Checkout redesign",
			}),
		).toHaveAttribute("aria-checked", "true");
		fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "No epic" }));
		expect(onChange).toHaveBeenCalledWith({ epicIds: ["e1", "none"] });
	});

	it("loads more epics from inside the menu", async () => {
		const onLoadMore = vi.fn();
		renderBar({
			epics: [{ id: "e1", title: "Checkout redesign" }],
			epicsPagination: { hasMore: true, isLoadingMore: false, onLoadMore },
		});
		fireEvent.click(screen.getByRole("button", { name: "Epic" }));
		fireEvent.click(
			await screen.findByRole("menuitem", { name: "Load more epics" }),
		);
		expect(onLoadMore).toHaveBeenCalledTimes(1);
	});

	it("has no epic menu while no epic is loaded", () => {
		renderBar();
		expect(
			screen.queryByRole("button", { name: "Epic" }),
		).not.toBeInTheDocument();
	});

	it("leaves out the assignees when the view groups by them", () => {
		renderBar({ showAssignees: false });
		expect(
			screen.queryByRole("button", { name: "Filter by Ana Ruiz" }),
		).not.toBeInTheDocument();
	});

	it("leaves out a menu that would offer fewer than two values", () => {
		renderBar({ taskTypes: [taskTypes[0]], statuses: [] });
		expect(
			screen.queryByRole("button", { name: "Type" }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Status" }),
		).not.toBeInTheDocument();
	});
});
