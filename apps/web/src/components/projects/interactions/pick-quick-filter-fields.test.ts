import { describe, expect, it } from "vitest";
import { pickQuickFilterFields } from "./view-settings-panel";

const DEFAULT = ["assignee", "type", "status", "epic"];

describe("pickQuickFilterFields", () => {
	it("stores any other set of fields as chosen, in order", () => {
		expect(pickQuickFilterFields(["status", "cf:team"], {})).toEqual([
			"status",
			"cf:team",
		]);
		// The same fields in another order is another choice.
		expect(
			pickQuickFilterFields(["type", "assignee", "status", "epic"], {}),
		).toEqual(["type", "assignee", "status", "epic"]);
	});

	it("leaves the default set unset when the team default is already it", () => {
		expect(pickQuickFilterFields(DEFAULT, {})).toBeUndefined();
		expect(
			pickQuickFilterFields(DEFAULT, { quick_filters: DEFAULT }),
		).toBeUndefined();
	});

	it("stores the default set explicitly so it can override another team default", () => {
		expect(pickQuickFilterFields(DEFAULT, { quick_filters: ["tags"] })).toEqual(
			DEFAULT,
		);
	});
});
