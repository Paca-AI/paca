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
	UNASSIGNED_ASSIGNEE_ID,
	updateQuickFilterSearch,
} from "./quick-filters";

/** A well-formed id; `n` tells them apart. */
const id = (n: number) =>
	`00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

describe("parseInteractionSearch", () => {
	it("keeps the filter params and the open task", () => {
		expect(
			parseInteractionSearch({
				assignee: `${id(1)},${id(2)}`,
				type: id(3),
				status: `${id(4)},${id(5)}`,
				epic: `none,${id(6)}`,
				taskId: "task-1",
			}),
		).toEqual({
			assignee: `${id(1)},${id(2)}`,
			type: id(3),
			status: `${id(4)},${id(5)}`,
			epic: `none,${id(6)}`,
			taskId: "task-1",
		});
	});

	it("leaves out absent, empty and malformed params", () => {
		expect(
			parseInteractionSearch({ assignee: "", type: " , ,", status: [id(1)] }),
		).toEqual({
			assignee: undefined,
			type: undefined,
			status: undefined,
			epic: undefined,
			taskId: undefined,
		});
	});

	it("trims ids and drops repeated ones", () => {
		expect(
			parseInteractionSearch({ status: ` ${id(1)}, ${id(2)} ,${id(1)}` })
				.status,
		).toBe(`${id(1)},${id(2)}`);
	});

	it("accepts a single priority, which the router parses as a number", () => {
		expect(parseInteractionSearch({ priority: 3 }).priority).toBe("3");
	});

	// The API answers 400 to a list request with a value it cannot read, and
	// the view then shows no tasks at all.
	it("leaves out ids the API would reject, and keeps the rest", () => {
		expect(
			parseInteractionSearch({
				assignee: `abc,${id(1)},${UNASSIGNED_ASSIGNEE_ID}`,
				reporter: `${id(4)},${UNASSIGNED_ASSIGNEE_ID}`,
				type: "abc",
				status: `${id(2)},1234`,
				epic: `${NO_EPIC_FILTER_ID},nope,${id(3)}`,
				sprint: "'; drop table tasks; --",
			}),
		).toMatchObject({
			assignee: `${id(1)},${UNASSIGNED_ASSIGNEE_ID}`,
			reporter: id(4),
			type: undefined,
			status: id(2),
			epic: `${NO_EPIC_FILTER_ID},${id(3)}`,
			sprint: undefined,
		});
	});

	it("keeps only the priorities there are", () => {
		expect(parseInteractionSearch({ priority: "4,9,abc,0" }).priority).toBe(
			"4,0",
		);
	});

	it("leaves out the side of a date range that is not a day", () => {
		expect(parseInteractionSearch({ start: "abc~2026-03-01" }).start).toBe(
			"~2026-03-01",
		);
		expect(parseInteractionSearch({ due: "2026-02-31~" }).due).toBeUndefined();
		expect(parseInteractionSearch({ due: "2026-3-1~tomorrow" }).due).toBe(
			undefined,
		);
	});

	it("leaves out the side of a points range that is not a whole number", () => {
		expect(parseInteractionSearch({ points: "1.5~8" }).points).toBe("~8");
		expect(parseInteractionSearch({ points: "two~" }).points).toBeUndefined();
	});
});

describe("quickFiltersFromSearch / quickFiltersToSearch", () => {
	it("round-trips a selection", () => {
		const filters = {
			...EMPTY_QUICK_FILTERS,
			assigneeIds: ["m1", "m2"],
			reporterIds: ["m3"],
			taskTypeIds: ["t1"],
			epicIds: [NO_EPIC_FILTER_ID, "e1"],
		};
		const search = quickFiltersToSearch(filters);
		expect(search).toMatchObject({
			assignee: "m1,m2",
			reporter: "m3",
			type: "t1",
			status: undefined,
			epic: "none,e1",
		});
		expect(quickFiltersFromSearch(search)).toEqual(filters);
	});

	it("round-trips every other field", () => {
		const filters = {
			...EMPTY_QUICK_FILTERS,
			sprintIds: ["sp1", "sp2"],
			priorities: ["3", "4"],
			tags: ["needs, review", "urgent"],
			startDate: { after: "2026-01-01", before: "2026-01-31" },
			dueDate: { before: "2026-03-01" },
			storyPoints: { min: 2, max: 8 },
			custom: {
				team: { selector: filterConfigOf(["core", "web"]) },
				budget: { min: 10 },
				due: { after: "2026-05-01" },
				note: { contains: "api" },
			},
		};
		const search = quickFiltersToSearch(filters);
		expect(search).toMatchObject({
			sprint: "sp1,sp2",
			priority: "3,4",
			tags: ["needs, review", "urgent"],
			start: "2026-01-01~2026-01-31",
			due: "~2026-03-01",
			points: "2~8",
			cf: {
				team: { values: ["core", "web"] },
				budget: { min: 10 },
				due: { after: "2026-05-01" },
				note: { contains: "api" },
			},
		});
		expect(quickFiltersFromSearch(search)).toEqual(filters);
	});

	it("reports a range or a custom filter as active", () => {
		expect(hasQuickFilters(quickFiltersFromSearch({ points: "~5" }))).toBe(
			true,
		);
		expect(
			hasQuickFilters(
				quickFiltersFromSearch({ cf: { team: { contains: "x" } } }),
			),
		).toBe(true);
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

describe("parseInteractionSearch (more fields)", () => {
	it("keeps the sprint, priority, tags, ranges and custom fields", () => {
		expect(
			parseInteractionSearch({
				sprint: id(7),
				priority: "3,4",
				tags: ["a", " b ", "a", ""],
				start: "2026-01-01~",
				due: "~2026-02-01",
				points: "1~5",
				cf: { team: { values: ["core"], min: "3" }, empty: {}, bad: 7 },
			}),
		).toMatchObject({
			sprint: id(7),
			priority: "3,4",
			tags: ["a", "b"],
			start: "2026-01-01~",
			due: "~2026-02-01",
			points: "1~5",
			cf: { team: { values: ["core"], min: 3 } },
		});
	});

	it("drops malformed values", () => {
		const parsed = parseInteractionSearch({
			tags: "not-a-list",
			start: "~",
			points: 5,
			cf: ["x"],
		});
		expect(parsed.tags).toBeUndefined();
		expect(parsed.start).toBeUndefined();
		expect(parsed.points).toBeUndefined();
		expect(parsed.cf).toBeUndefined();
	});

	it("ignores a number range bound that is not a number", () => {
		expect(quickFiltersFromSearch({ points: "abc~7" }).storyPoints).toEqual({
			min: undefined,
			max: 7,
		});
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

describe("updateQuickFilterSearch", () => {
	it("replaces only the fields the change names", () => {
		expect(
			updateQuickFilterSearch({ assignee: id(1), status: id(2) }, (f) => ({
				statusIds: toggleId(f.statusIds, id(3)),
			})),
		).toMatchObject({ assignee: id(1), status: `${id(2)},${id(3)}` });
	});

	// Two toggles in a row: the second is applied to the search params the
	// first left, whatever the bar was showing when it was clicked.
	it("builds a second change on the first", () => {
		const toggle = (assignee: string) => (search: object) =>
			updateQuickFilterSearch(search, (f) => ({
				assigneeIds: toggleId(f.assigneeIds, assignee),
			}));
		expect(toggle(id(2))(toggle(id(1))({})).assignee).toBe(`${id(1)},${id(2)}`);
	});

	it("clears every filter", () => {
		expect(
			hasQuickFilters(
				quickFiltersFromSearch(
					updateQuickFilterSearch(
						{ assignee: id(1), points: "2~8" },
						() => EMPTY_QUICK_FILTERS,
					),
				),
			),
		).toBe(false);
	});
});
