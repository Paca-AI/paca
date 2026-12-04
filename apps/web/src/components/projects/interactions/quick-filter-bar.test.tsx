import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

vi.mock("@/hooks/use-member-search", () => ({
	useMemberSearch: () => ({
		members: [
			{ id: "m1", username: "ana", full_name: "Ana Ruiz" },
			{ id: "m2", username: "leo", full_name: "Leo Paz" },
		],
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
		<QuickFilterBar
			projectId="p1"
			filters={EMPTY_QUICK_FILTERS}
			onChange={onChange}
			onClear={onClear}
			showAssignees
			taskTypes={taskTypes}
			statuses={statuses}
			{...overrides}
		/>,
	);
	return { onChange, onClear };
}

const withFilters = (patch: Partial<QuickFilters>): QuickFilters => ({
	...EMPTY_QUICK_FILTERS,
	...patch,
});

describe("QuickFilterBar", () => {
	it("offers assignees, types and statuses", () => {
		renderBar();
		expect(
			screen.getByRole("button", { name: "Filter by Ana Ruiz" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Type" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Status" })).toBeInTheDocument();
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
