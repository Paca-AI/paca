import { describe, expect, it } from "vitest";
import type { CustomFieldDefinition } from "@/lib/project-api";
import {
	availableQuickFilterFields,
	customFieldKeyOf,
	customQuickFilterKey,
	DEFAULT_QUICK_FILTER_FIELDS,
	quickFilterFieldOptions,
	resolveQuickFilterFields,
	visibleQuickFilters,
} from "./quick-filter-fields";
import { EMPTY_QUICK_FILTERS, type QuickFilters } from "./quick-filters";

const field = (field_key: string, display_name: string) =>
	({ field_key, display_name }) as CustomFieldDefinition;

const everything: QuickFilters = {
	assigneeIds: ["m1"],
	reporterIds: ["m2"],
	taskTypeIds: ["t1"],
	statusIds: ["s1"],
	epicIds: ["e1"],
	sprintIds: ["sp1"],
	priorities: ["3"],
	tags: ["urgent"],
	startDate: { after: "2026-01-01" },
	dueDate: { before: "2026-02-01" },
	storyPoints: { min: 1 },
	custom: { team: { contains: "core" }, region: { contains: "eu" } },
};

describe("resolveQuickFilterFields", () => {
	it("falls back to the default set when the view saved none", () => {
		expect(resolveQuickFilterFields(undefined)).toEqual([
			...DEFAULT_QUICK_FILTER_FIELDS,
		]);
		expect(resolveQuickFilterFields([])).toEqual([
			...DEFAULT_QUICK_FILTER_FIELDS,
		]);
	});

	it("keeps the view's own fields in their saved order", () => {
		expect(resolveQuickFilterFields(["tags", "status"])).toEqual([
			"tags",
			"status",
		]);
	});
});

describe("custom field keys", () => {
	it("round-trips a field key", () => {
		expect(customFieldKeyOf(customQuickFilterKey("team"))).toBe("team");
	});

	it("tells a built-in key from a custom one", () => {
		expect(customFieldKeyOf("status")).toBeNull();
	});
});

describe("quickFilterFieldOptions", () => {
	it("offers every built-in field, then the custom ones", () => {
		const t = ((key: string) => key) as never;
		const options = quickFilterFieldOptions([field("team", "Team")], t);
		expect(options.map((o) => o.key)).toEqual([
			"assignee",
			"reporter",
			"type",
			"status",
			"epic",
			"sprint",
			"priority",
			"tags",
			"start_date",
			"due_date",
			"story_points",
			"cf:team",
		]);
		expect(options.at(-1)?.label).toBe("Team");
	});

	it("leaves the sprint out for a user who may not read the sprints", () => {
		const t = ((key: string) => key) as never;
		const keys = (canReadSprints: boolean) =>
			quickFilterFieldOptions([], t, { canReadSprints }).map((o) => o.key);
		expect(keys(false)).not.toContain("sprint");
		expect(keys(false)).toEqual(keys(true).filter((key) => key !== "sprint"));
	});
});

describe("visibleQuickFilters", () => {
	it("keeps what the bar lists and drops the rest", () => {
		const shown = visibleQuickFilters(everything, [
			"status",
			"tags",
			"cf:team",
		]);
		expect(shown.statusIds).toEqual(["s1"]);
		expect(shown.tags).toEqual(["urgent"]);
		expect(shown.custom).toEqual({ team: { contains: "core" } });
		expect(shown.assigneeIds).toEqual([]);
		expect(shown.reporterIds).toEqual([]);
		expect(shown.taskTypeIds).toEqual([]);
		expect(shown.epicIds).toEqual([]);
		expect(shown.sprintIds).toEqual([]);
		expect(shown.priorities).toEqual([]);
		expect(shown.startDate).toEqual({});
		expect(shown.dueDate).toEqual({});
		expect(shown.storyPoints).toEqual({});
	});

	it("keeps every dimension when the bar lists every field", () => {
		const all = [
			"assignee",
			"reporter",
			"type",
			"status",
			"epic",
			"sprint",
			"priority",
			"tags",
			"start_date",
			"due_date",
			"story_points",
			"cf:team",
			"cf:region",
		];
		expect(visibleQuickFilters(everything, all)).toEqual(everything);
	});

	it("yields no filters when none of the picked fields is listed", () => {
		expect(visibleQuickFilters(everything, [])).toEqual(EMPTY_QUICK_FILTERS);
	});
});

describe("availableQuickFilterFields", () => {
	const backlog = { columnBy: "status", context: "backlog" };
	const everything = [
		"assignee",
		"reporter",
		"type",
		"status",
		"epic",
		"sprint",
		"priority",
		"cf:team",
	];

	it("offers the view's fields in their saved order", () => {
		expect(availableQuickFilterFields(["tags", "status"], backlog)).toEqual([
			"tags",
			"status",
		]);
	});

	it("offers the default set to a view that saved none", () => {
		expect(availableQuickFilterFields(undefined, backlog)).toEqual([
			...DEFAULT_QUICK_FILTER_FIELDS,
		]);
	});

	it.each([
		"assignee",
		"reporter",
		"type",
		"sprint",
	])("leaves out %s when the view is grouped by it", (columnBy) => {
		expect(
			availableQuickFilterFields(everything, { ...backlog, columnBy }),
		).not.toContain(columnBy);
	});

	it("leaves out the custom field the view is grouped by", () => {
		expect(
			availableQuickFilterFields(everything, { ...backlog, columnBy: "team" }),
		).not.toContain("cf:team");
	});

	it("leaves out sprint for a user who may not read the sprints", () => {
		expect(
			availableQuickFilterFields(everything, {
				...backlog,
				canReadSprints: false,
			}),
		).not.toContain("sprint");
	});

	it("keeps sprint on the backlog and the timeline, but not on a sprint page", () => {
		expect(availableQuickFilterFields(everything, backlog)).toContain("sprint");
		expect(
			availableQuickFilterFields(everything, {
				columnBy: "status",
				context: "timeline",
			}),
		).toContain("sprint");
		expect(
			availableQuickFilterFields(everything, {
				columnBy: "status",
				context: "sprint",
			}),
		).not.toContain("sprint");
	});

	it("leaves out epic on the timeline", () => {
		expect(
			availableQuickFilterFields(everything, {
				columnBy: "status",
				context: "timeline",
			}),
		).not.toContain("epic");
	});

	it("leaves out a custom field the project no longer has", () => {
		expect(
			availableQuickFilterFields(["status", "cf:gone"], {
				...backlog,
				customFieldKeys: ["team"],
			}),
		).toEqual(["status"]);
	});

	it("keeps a custom field while the project's fields are still loading", () => {
		expect(availableQuickFilterFields(["cf:team"], backlog)).toEqual([
			"cf:team",
		]);
	});

	it("falls back to the default set when nothing the view saved is left", () => {
		expect(
			availableQuickFilterFields(["cf:gone"], {
				...backlog,
				customFieldKeys: [],
			}),
		).toEqual([...DEFAULT_QUICK_FILTER_FIELDS]);
		// Even when the grouping then hides one of the default fields.
		expect(
			availableQuickFilterFields(["sprint"], {
				columnBy: "assignee",
				context: "sprint",
			}),
		).toEqual(["type", "status", "epic"]);
	});
});
