import { describe, expect, it } from "vitest";
import {
	PROJECT_PAGES,
	parseHiddenPages,
	withHiddenPages,
} from "./project-pages";

describe("PROJECT_PAGES", () => {
	it("lists the pages in the API's order", () => {
		expect(PROJECT_PAGES).toEqual([
			"timeline",
			"backlog",
			"sprints",
			"docs",
			"files",
		]);
	});
});

describe("parseHiddenPages", () => {
	it("reads the hidden pages in canonical order", () => {
		expect(
			parseHiddenPages({ pages: { hidden: ["files", "timeline"] } }),
		).toEqual(["timeline", "files"]);
	});

	it("hides nothing for a project that never chose", () => {
		expect(parseHiddenPages(undefined)).toEqual([]);
		expect(parseHiddenPages({})).toEqual([]);
		expect(parseHiddenPages({ pages: {} })).toEqual([]);
	});

	it.each([
		["a string", "timeline"],
		["an array", ["timeline"]],
		["null", null],
		["a non-array hidden", { hidden: "timeline" }],
		["an object hidden", { hidden: { timeline: true } }],
	])("ignores pages set to %s", (_, pages) => {
		expect(parseHiddenPages({ pages })).toEqual([]);
	});

	it("ignores unknown and non-string entries and duplicates", () => {
		expect(
			parseHiddenPages({
				pages: { hidden: ["board", 1, null, "docs", "docs", "Timeline"] },
			}),
		).toEqual(["docs"]);
	});
});

describe("withHiddenPages", () => {
	it("keeps the project's other settings", () => {
		expect(
			withHiddenPages({ start_page: "backlog", jev: { autofill: true } }, [
				"files",
			]),
		).toEqual({
			start_page: "backlog",
			jev: { autofill: true },
			pages: { hidden: ["files"] },
		});
	});

	it("stores the pages once each, in canonical order", () => {
		expect(
			withHiddenPages(undefined, ["files", "timeline", "files", "sprints"]),
		).toEqual({ pages: { hidden: ["timeline", "sprints", "files"] } });
	});

	it("replaces the hidden pages and stores an empty list to show them all", () => {
		const settings = { pages: { hidden: ["docs"] } };
		expect(withHiddenPages(settings, [])).toEqual({ pages: { hidden: [] } });
		expect(settings).toEqual({ pages: { hidden: ["docs"] } });
	});

	it("replaces a malformed pages value", () => {
		expect(withHiddenPages({ pages: "docs" }, ["docs"])).toEqual({
			pages: { hidden: ["docs"] },
		});
	});
});
