import { describe, expect, it } from "vitest";
import type { CustomFieldDefinition } from "@/lib/project-api";
import {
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
