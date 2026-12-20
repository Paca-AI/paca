import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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

const sprintList = vi.hoisted(() => ({
	sprints: [] as { id: string; name: string }[],
}));

vi.mock("@/hooks/use-sprint-search", () => ({
	useSprintSearch: () => ({
		query: "",
		onQueryChange: () => {},
		sprints: sprintList.sprints,
		total: sprintList.sprints.length,
		isLoading: false,
		hasMore: false,
		isLoadingMore: false,
		isError: false,
		onLoadMore: () => {},
	}),
}));

const epicSearch = vi.hoisted(() => ({ calls: [] as (string | undefined)[] }));

vi.mock("./use-epic-search", () => ({
	useEpicSearch: (
		_projectId: string,
		epicTypeId: string | undefined,
		_enabled: boolean,
	) => {
		epicSearch.calls.push(epicTypeId);
		return {
			search: "",
			setSearch: () => {},
			isSearching: false,
			results: [],
			isLoading: false,
			pagination: {
				hasMore: false,
				isLoadingMore: false,
				onLoadMore: () => {},
			},
		};
	},
}));

vi.mock("@/lib/project-api", async (original) => ({
	...(await original<typeof import("@/lib/project-api")>()),
	projectMemberTotalQueryOptions: () => ({
		queryKey: ["member-total", team.total],
		queryFn: async () => team.total,
	}),
}));

vi.mock("@/lib/interaction-api", async (original) => ({
	...(await original<typeof import("@/lib/interaction-api")>()),
	projectTagsQueryOptions: () => ({
		queryKey: ["project-tags"],
		queryFn: async () => ["backend", "urgent"],
	}),
}));

import type {
	CustomFieldDefinition,
	TaskStatus,
	TaskType,
} from "@/lib/project-api";
import { QuickFilterBar } from "./quick-filter-bar";
import {
	EMPTY_QUICK_FILTERS,
	type QuickFilters,
	type QuickFilterUpdate,
} from "./quick-filters";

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
	const onChange = vi.fn<(update: QuickFilterUpdate) => void>();
	const onClear = vi.fn();
	const filters = overrides.filters ?? EMPTY_QUICK_FILTERS;
	render(
		<QueryClientProvider client={new QueryClient()}>
			<QuickFilterBar
				projectId="p1"
				filters={EMPTY_QUICK_FILTERS}
				onChange={onChange}
				onClear={onClear}
				taskTypes={taskTypes}
				statuses={statuses}
				{...overrides}
			/>
		</QueryClientProvider>,
	);
	/** The fields the last change replaces, applied to the filters shown. */
	const change = () => onChange.mock.lastCall?.[0](filters);
	/** The filters after every change so far, each applied on the one before. */
	const afterAllChanges = () => {
		let current = filters;
		for (const [update] of onChange.mock.calls) {
			current = { ...current, ...update(current) };
		}
		return current;
	};
	return { onChange, onClear, change, afterAllChanges };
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
		const { change } = renderBar({
			filters: withFilters({ assigneeIds: ["m1"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: "Unassigned" }));
		expect(change()).toEqual({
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
		const { change } = renderBar();
		expect(screen.getAllByRole("button", { name: /^Filter by/ })).toHaveLength(
			5,
		);
		const more = await screen.findByRole("button", { name: "Show 7 more" });
		expect(more).toHaveTextContent("+7");
		fireEvent.click(more);
		fireEvent.click(await screen.findByText("Member 8"));
		expect(change()).toEqual({ assigneeIds: ["m8"] });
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

	it("filters by reporter when the view lists that field", async () => {
		const { change } = renderBar({
			fields: ["reporter"],
			filters: withFilters({ reporterIds: ["m1"] }),
		});
		const button = screen.getByRole("button", { name: /^Reporter/ });
		expect(button).toHaveTextContent("Reporter1");
		fireEvent.click(button);
		fireEvent.click(await screen.findByText("Leo Paz"));
		expect(change()).toEqual({ reporterIds: ["m1", "m2"] });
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
		const { change } = renderBar({
			filters: withFilters({ assigneeIds: ["m1"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: "Filter by Leo Paz" }));
		expect(change()).toEqual({ assigneeIds: ["m1", "m2"] });
		fireEvent.click(screen.getByRole("button", { name: "Filter by Ana Ruiz" }));
		expect(change()).toEqual({ assigneeIds: [] });
	});

	// The bar is not rendered again between the two clicks, as when the
	// navigation of the first has not reached the page yet.
	it("keeps the first of two toggles made before it is rendered again", () => {
		const { afterAllChanges } = renderBar();
		fireEvent.click(screen.getByRole("button", { name: "Filter by Ana Ruiz" }));
		fireEvent.click(screen.getByRole("button", { name: "Filter by Leo Paz" }));
		expect(afterAllChanges().assigneeIds).toEqual(["m1", "m2"]);
	});

	it("picks a status with the arrow keys and Enter", async () => {
		const user = userEvent.setup();
		const { change } = renderBar();
		await user.click(screen.getByRole("button", { name: "Status" }));
		await screen.findByRole("option", { name: "Done" });
		await user.keyboard("{ArrowDown}{ArrowDown}{Enter}");
		expect(change()).toEqual({ statusIds: ["s-done"] });
	});

	it("unpicks a status from the keyboard", async () => {
		const user = userEvent.setup();
		const { change } = renderBar({
			filters: withFilters({ statusIds: ["s-todo", "s-done"] }),
		});
		await user.click(screen.getByRole("button", { name: /^Status/ }));
		await screen.findByRole("option", { name: "Done" });
		await user.keyboard("{ArrowDown}{Enter}");
		expect(change()).toEqual({ statusIds: ["s-done"] });
	});

	it("adds a type picked from its menu", async () => {
		const { change } = renderBar();
		fireEvent.click(screen.getByRole("button", { name: "Type" }));
		fireEvent.click(await screen.findByRole("option", { name: "Bug" }));
		expect(change()).toEqual({ taskTypeIds: ["t-bug"] });
	});

	it("removes a status that was already picked", async () => {
		const { change } = renderBar({
			filters: withFilters({ statusIds: ["s-todo", "s-done"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Status/ }));
		const done = await screen.findByRole("option", { name: "Done" });
		// A picked row carries the check mark the task detail pickers use.
		expect(done.querySelector(".lucide-check")).not.toBeNull();
		fireEvent.click(done);
		expect(change()).toEqual({ statusIds: ["s-todo"] });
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
		const { change } = renderBar({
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
		expect(change()).toEqual({ epicIds: ["e1", "none"] });
	});

	it("opens the task detail's epic dropdown, with its search box", async () => {
		renderBar({ epics: [{ id: "e1", title: "Checkout redesign" }] });
		fireEvent.click(screen.getByRole("button", { name: "Epic" }));
		expect(
			await screen.findByPlaceholderText("Search epics…"),
		).toBeInTheDocument();
	});

	it("searches epics by the project's epic type, not by the types the view lists", () => {
		epicSearch.calls.length = 0;
		renderBar({
			epics: [{ id: "e1", title: "Checkout redesign" }],
			epicTypeId: "type-epic",
			// The view lists no epic type among its task types.
			taskTypes,
		});
		expect(epicSearch.calls).toContain("type-epic");
	});

	it("has no epic menu while no epic is loaded", () => {
		renderBar();
		expect(
			screen.queryByRole("button", { name: "Epic" }),
		).not.toBeInTheDocument();
	});

	it("leaves out the assignees when the view groups by them", () => {
		renderBar({ fields: ["type", "status"] });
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

const customField = (
	overrides: Partial<CustomFieldDefinition>,
): CustomFieldDefinition => ({
	id: "cf-id",
	project_id: "p1",
	field_key: "team",
	display_name: "Team",
	field_type: "select",
	options: [],
	is_required: false,
	use_in_search: false,
	rows: 1,
	...stamp,
	...overrides,
});

describe("QuickFilterBar fields", () => {
	beforeEach(() => {
		team.members = [{ id: "m1", username: "ana", full_name: "Ana Ruiz" }];
		team.total = 1;
		sprintList.sprints = [
			{ id: "sp1", name: "Sprint 1" },
			{ id: "sp2", name: "Sprint 2" },
		];
	});

	it("lists only the fields it is given, in that order", () => {
		renderBar({ fields: ["status", "type"] });
		const names = screen
			.getAllByRole("button")
			.map((b) => b.textContent)
			.filter((text) => text === "Status" || text === "Type");
		expect(names).toEqual(["Status", "Type"]);
		expect(
			screen.queryByRole("button", { name: "Filter by Ana Ruiz" }),
		).not.toBeInTheDocument();
	});

	it("picks sprints from a searchable list", async () => {
		const { change } = renderBar({ fields: ["sprint"] });
		fireEvent.click(screen.getByRole("button", { name: "Sprint" }));
		fireEvent.click(await screen.findByRole("option", { name: "Sprint 2" }));
		expect(change()).toEqual({ sprintIds: ["sp2"] });
	});

	it("picks priorities", async () => {
		const { change } = renderBar({
			fields: ["priority"],
			filters: withFilters({ priorities: ["4"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Priority/ }));
		fireEvent.click(await screen.findByRole("option", { name: "High" }));
		expect(change()).toEqual({ priorities: ["4", "3"] });
	});

	it("toggles tags picked from the project's existing tags", async () => {
		const { change } = renderBar({
			fields: ["tags"],
			filters: withFilters({ tags: ["urgent"] }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Tags/ }));
		fireEvent.click(await screen.findByRole("option", { name: "backend" }));
		expect(change()).toEqual({ tags: ["urgent", "backend"] });
		fireEvent.click(screen.getByRole("option", { name: "urgent" }));
		expect(change()).toEqual({ tags: [] });
	});

	it("sets a due date range", async () => {
		const { change } = renderBar({ fields: ["due_date"] });
		fireEvent.click(screen.getByRole("button", { name: "Due Date" }));
		const [from] = await screen.findAllByPlaceholderText("Min");
		fireEvent.change(from, { target: { value: "2026-02-01" } });
		expect(change()).toEqual({
			dueDate: { after: "2026-02-01", before: undefined },
		});
	});

	it("sets a story points range", async () => {
		const { change } = renderBar({
			fields: ["story_points"],
			filters: withFilters({ storyPoints: { max: 8 } }),
		});
		fireEvent.click(screen.getByRole("button", { name: /^Story Points/ }));
		const [min] = await screen.findAllByPlaceholderText("Min");
		fireEvent.change(min, { target: { value: "3" } });
		expect(change()).toEqual({
			storyPoints: { min: 3, max: 8 },
		});
	});

	it("shows a range filter as one picked value", () => {
		renderBar({
			fields: ["start_date"],
			filters: withFilters({ startDate: { before: "2026-03-01" } }),
		});
		expect(
			screen.getByRole("button", { name: /^Start Date/ }),
		).toHaveTextContent("Start Date1");
	});

	it("picks the options of a select custom field", async () => {
		const { change } = renderBar({
			fields: ["cf:team"],
			customFields: [
				customField({
					options: [{ value: "core" }, { value: "web" }] as never,
				}),
			],
		});
		fireEvent.click(screen.getByRole("button", { name: "Team" }));
		fireEvent.click(await screen.findByRole("option", { name: "web" }));
		expect(change()).toEqual({
			custom: { team: { selector: { all: false, items: { web: true } } } },
		});
	});

	it("drops a custom field filter once its last option is unpicked", async () => {
		const { change } = renderBar({
			fields: ["cf:team"],
			filters: withFilters({
				custom: { team: { selector: { all: false, items: { web: true } } } },
			}),
			customFields: [
				customField({
					options: [{ value: "core" }, { value: "web" }] as never,
				}),
			],
		});
		fireEvent.click(screen.getByRole("button", { name: /^Team/ }));
		fireEvent.click(await screen.findByRole("option", { name: "web" }));
		expect(change()).toEqual({ custom: {} });
	});

	it("filters a text custom field by what it contains", async () => {
		const { change } = renderBar({
			fields: ["cf:note"],
			customFields: [
				customField({
					field_key: "note",
					display_name: "Note",
					field_type: "text",
				}),
			],
		});
		fireEvent.click(screen.getByRole("button", { name: "Note" }));
		fireEvent.change(await screen.findByRole("textbox"), {
			target: { value: "api" },
		});
		await waitFor(() =>
			expect(change()).toEqual({
				custom: { note: { contains: "api" } },
			}),
		);
	});

	it("skips a custom field the project no longer has", () => {
		renderBar({ fields: ["cf:gone", "status"] });
		expect(screen.getByRole("button", { name: "Status" })).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Gone" })).toBeNull();
	});

	it("offers to clear a filter set on a custom field", () => {
		const { onClear } = renderBar({
			fields: ["cf:note"],
			filters: withFilters({ custom: { note: { contains: "x" } } }),
			customFields: [
				customField({
					field_key: "note",
					display_name: "Note",
					field_type: "text",
				}),
			],
		});
		fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
		expect(onClear).toHaveBeenCalledTimes(1);
	});
});
