import { describe, expect, it } from "vitest";
import { canEditProjectSettings } from "./project-settings-permissions";

describe("project settings edit permission", () => {
	it("keeps project editing read-only without project-scoped write permission", () => {
		expect(canEditProjectSettings(false)).toBe(false);
	});

	it("allows project editing with project-scoped write permission", () => {
		expect(canEditProjectSettings(true)).toBe(true);
	});
});
