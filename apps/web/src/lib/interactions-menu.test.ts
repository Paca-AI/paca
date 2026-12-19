import { describe, expect, it } from "vitest";
import {
	MENU_SECTIONS,
	parseMenuOrder,
	swapWithNeighbour,
	withMenuOrder,
} from "./interactions-menu";

describe("parseMenuOrder", () => {
	it("is the default order for a project that never set one", () => {
		expect(parseMenuOrder(undefined)).toEqual([...MENU_SECTIONS]);
		expect(parseMenuOrder({})).toEqual([...MENU_SECTIONS]);
		expect(parseMenuOrder({ interactions_menu: "first" })).toEqual([
			...MENU_SECTIONS,
		]);
	});

	it("reads the order the settings give", () => {
		expect(
			parseMenuOrder({
				interactions_menu: {
					order: [
						"open_sprints",
						"backlog",
						"planned_sprints",
						"timeline",
						"completed_sprints",
					],
				},
			}),
		).toEqual([
			"open_sprints",
			"backlog",
			"planned_sprints",
			"timeline",
			"completed_sprints",
		]);
	});

	it("keeps every section once, whatever the settings name", () => {
		expect(
			parseMenuOrder({
				interactions_menu: {
					order: ["backlog", "board", "backlog", 3, "open_sprints"],
				},
			}),
		).toEqual([
			"backlog",
			"open_sprints",
			"timeline",
			"planned_sprints",
			"completed_sprints",
		]);
	});
});

describe("withMenuOrder", () => {
	it("replaces the order and keeps the rest of the settings", () => {
		const order = parseMenuOrder({
			interactions_menu: { order: ["backlog"] },
		});
		expect(
			withMenuOrder(
				{
					enforce_blocking_links: true,
					interactions_menu: { order: ["timeline"], other: 1 },
				},
				order,
			),
		).toEqual({
			enforce_blocking_links: true,
			interactions_menu: { order, other: 1 },
		});
	});
});

describe("swapWithNeighbour", () => {
	it("moves an item one place up or down", () => {
		expect(swapWithNeighbour(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"]);
		expect(swapWithNeighbour(["a", "b", "c"], 1, 1)).toEqual(["a", "c", "b"]);
	});

	it("leaves the list alone at its ends", () => {
		expect(swapWithNeighbour(["a", "b"], 0, -1)).toEqual(["a", "b"]);
		expect(swapWithNeighbour(["a", "b"], 1, 1)).toEqual(["a", "b"]);
	});
});
