import { describe, expect, it } from "vitest";

import {
	canSeeMenuSection,
	canSeePin,
	interactionPageAccess,
	interactionPageAccessFromActions,
} from "./interaction-page-access";

const granting =
	(...actions: string[]) =>
	(action: string) =>
		actions.includes(action);

describe("interactionPageAccess", () => {
	it("opens the Timeline and the backlog to tasks:read with views:read", () => {
		expect(interactionPageAccess(granting("tasks:read", "views:read"))).toEqual(
			{ timeline: true, backlog: true, sprints: false, any: true },
		);
	});

	it("needs both tasks:read and views:read for the Timeline and the backlog", () => {
		for (const has of [granting("tasks:read"), granting("views:read")]) {
			const access = interactionPageAccess(has);
			expect(access.timeline).toBe(false);
			expect(access.backlog).toBe(false);
		}
	});

	it("opens the sprints to sprints:read alone", () => {
		expect(interactionPageAccess(granting("sprints:read"))).toEqual({
			timeline: false,
			backlog: false,
			sprints: true,
			any: true,
		});
	});

	it("opens nothing without any of the actions", () => {
		expect(interactionPageAccess(granting("tasks:write")).any).toBe(false);
	});
});

describe("interactionPageAccessFromActions", () => {
	it("counts actions granted workspace-wide and in the project together", () => {
		expect(
			interactionPageAccessFromActions(["tasks:read"], ["views:read"]).backlog,
		).toBe(true);
	});

	it("honours wildcards", () => {
		expect(interactionPageAccessFromActions([], ["*"])).toEqual({
			timeline: true,
			backlog: true,
			sprints: true,
			any: true,
		});
		expect(interactionPageAccessFromActions(["sprints:*"], []).sprints).toBe(
			true,
		);
	});
});

describe("canSeeMenuSection and canSeePin", () => {
	const ticketsOnly = interactionPageAccess(
		granting("tasks:read", "views:read"),
	);
	const sprintsOnly = interactionPageAccess(granting("sprints:read"));

	it("shows the Timeline and the backlog sections by their own pages", () => {
		expect(canSeeMenuSection("timeline", ticketsOnly)).toBe(true);
		expect(canSeeMenuSection("backlog", ticketsOnly)).toBe(true);
		expect(canSeeMenuSection("timeline", sprintsOnly)).toBe(false);
		expect(canSeeMenuSection("backlog", sprintsOnly)).toBe(false);
	});

	it("shows every sprint section by sprints:read", () => {
		for (const section of [
			"open_sprints",
			"planned_sprints",
			"completed_sprints",
		] as const) {
			expect(canSeeMenuSection(section, sprintsOnly)).toBe(true);
			expect(canSeeMenuSection(section, ticketsOnly)).toBe(false);
		}
	});

	it("shows a pin only when its page is open", () => {
		expect(canSeePin("backlog", ticketsOnly)).toBe(true);
		expect(canSeePin("sprint:s1", ticketsOnly)).toBe(false);
		expect(canSeePin("timeline", sprintsOnly)).toBe(false);
		expect(canSeePin("sprint:s1", sprintsOnly)).toBe(true);
	});
});
