import { describe, expect, it } from "vitest";
import { resolveFilterConfig } from "@/lib/interaction-api";
import {
	EMPTY_QUICK_FILTERS,
	filterConfigOf,
	hasQuickFilters,
	NO_EPIC_FILTER_ID,
	parseInteractionSearch,
	quickFiltersFromSearch,
	quickFiltersToSearch,
	selectedAmong,
	toggleId,
} from "./quick-filters";

describe("parseInteractionSearch", () => {
	it("keeps the filter params and the open task", () => {
		expect(
			parseInteractionSearch({
				assignee: "m1,m2",
				type: "t1",
				status: "s1,s2",
				epic: "none,e1",
				taskId: "task-1",
			}),
		).toEqual({
			assignee: "m1,m2",
			type: "t1",
			status: "s1,s2",
			epic: "none,e1",
			taskId: "task-1",
		});
	});

	it("leaves out absent, empty and malformed params", () => {
		expect(
			parseInteractionSearch({ assignee: "", type: " , ,", status: ["s1"] }),
		).toEqual({
			assignee: undefined,
			type: undefined,
			status: undefined,
			epic: undefined,
			taskId: undefined,
		});
	});

	it("trims ids and drops repeated ones", () => {
		expect(parseInteractionSearch({ status: " s1, s2 ,s1" }).status).toBe(
			"s1,s2",
		);
	});

	it("accepts a single all-digit id, which the router parses as a number", () => {
		expect(parseInteractionSearch({ type: 42 }).type).toBe("42");
	});
});

describe("quickFiltersFromSearch / quickFiltersToSearch", () => {
	it("round-trips a selection", () => {
		const filters = {
			assigneeIds: ["m1", "m2"],
			taskTypeIds: ["t1"],
			statusIds: [],
			epicIds: [NO_EPIC_FILTER_ID, "e1"],
		};
		const search = quickFiltersToSearch(filters);
		expect(search).toEqual({
			assignee: "m1,m2",
			type: "t1",
			status: undefined,
			epic: "none,e1",
		});
		expect(quickFiltersFromSearch(search)).toEqual(filters);
	});

	it("reads an empty search as no filters", () => {
		const filters = quickFiltersFromSearch({});
		expect(filters).toEqual(EMPTY_QUICK_FILTERS);
		expect(hasQuickFilters(filters)).toBe(false);
	});

	it("reports a selection on any field as active", () => {
		expect(hasQuickFilters(quickFiltersFromSearch({ status: "s1" }))).toBe(
			true,
		);
	});
});

describe("toggleId", () => {
	it("adds an id that is not selected and removes one that is", () => {
		expect(toggleId(["a"], "b")).toEqual(["a", "b"]);
		expect(toggleId(["a", "b"], "a")).toEqual(["b"]);
	});
});

describe("selectedAmong", () => {
	it("drops the ids the view does not offer", () => {
		expect(selectedAmong(["a", "gone", "b"], ["a", "b", "c"])).toEqual([
			"a",
			"b",
		]);
	});

	it("keeps the selection untouched while the options are still loading", () => {
		const selected = ["a", "b"];
		expect(selectedAmong(selected, undefined)).toBe(selected);
	});

	it("returns the same array when nothing was dropped", () => {
		const selected = ["a", "b"];
		expect(selectedAmong(selected, ["b", "a"])).toBe(selected);
	});
});

describe("filterConfigOf", () => {
	it("builds a view filter that selects exactly the given ids", () => {
		expect(
			resolveFilterConfig(filterConfigOf(["s2", "s3"]), ["s1", "s2", "s3"]),
		).toEqual(["s2", "s3"]);
	});
});
