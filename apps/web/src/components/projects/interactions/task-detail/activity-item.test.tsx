import { describe, expect, it } from "vitest";
import i18n from "@/i18n";
import {
	type ActivityNameMaps,
	describeTaskChange,
	type FieldChange,
} from "./activity-item";

const names: ActivityNameMaps = {
	members: () => undefined,
	sprints: (id) => (id === "kept-sprint-id" ? "Sprint 8" : undefined),
};

const describeSprint = (change: Omit<FieldChange, "field">) =>
	describeTaskChange(
		{ field: "sprint", ...change },
		names,
		i18n.getFixedT("en", "projects"),
	);

describe("a task's sprint change", () => {
	it("names a sprint that is still there", () => {
		expect(describeSprint({ old: "kept-sprint-id", new: "" })).toBe(
			'removed from sprint "Sprint 8"',
		);
	});

	it("names a deleted sprint by the name kept in the entry", () => {
		expect(
			describeSprint({
				old: "7f3a2b1c-gone",
				new: "",
				old_name: "Sprint 7",
			}),
		).toBe('removed from sprint "Sprint 7"');
	});
});
