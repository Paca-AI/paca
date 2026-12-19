import { describe, expect, it } from "vitest";

import {
	canSeeMenuEntry,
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

	it("opens the sprints to sprints:read with tasks:read and views:read", () => {
		expect(
			interactionPageAccess(
				granting("sprints:read", "tasks:read", "views:read"),
			),
		).toEqual({ timeline: true, backlog: true, sprints: true, any: true });
	});

	it("keeps the sprints closed to sprints:read without the tasks and views", () => {
		for (const has of [
			granting("sprints:read"),
			granting("sprints:read", "tasks:read"),
			granting("sprints:read", "views:read"),
		]) {
			expect(interactionPageAccess(has).sprints).toBe(false);
		}
		expect(interactionPageAccess(granting("sprints:read")).any).toBe(false);
	});

	it("opens nothing without any of the actions", () => {
		expect(interactionPageAccess(granting("tasks:write")).any).toBe(false);
	});

	it("closes the pages the project hides, whatever the user holds", () => {
		expect(interactionPageAccess(() => true, ["timeline", "sprints"])).toEqual({
			timeline: false,
			backlog: true,
			sprints: false,
			any: true,
		});
		expect(
			interactionPageAccess(() => true, ["timeline", "backlog", "sprints"]).any,
		).toBe(false);
	});

	it("leaves pages outside the Interactions menu out of it", () => {
		expect(interactionPageAccess(() => true, ["docs", "files"])).toEqual({
			timeline: true,
			backlog: true,
			sprints: true,
			any: true,
		});
	});
});

describe("interactionPageAccessFromActions", () => {
	it("counts actions granted workspace-wide and in the project together", () => {
		expect(
			interactionPageAccessFromActions(["tasks:read"], ["views:read"]).backlog,
		).toBe(true);
	});

	it("closes the pages the project hides", () => {
		expect(interactionPageAccessFromActions([], ["*"], ["backlog"])).toEqual({
			timeline: true,
			backlog: false,
			sprints: true,
			any: true,
		});
	});

	it("honours wildcards", () => {
		expect(interactionPageAccessFromActions([], ["*"])).toEqual({
			timeline: true,
			backlog: true,
			sprints: true,
			any: true,
		});
		expect(
			interactionPageAccessFromActions(["sprints:*"], ["tasks:*", "views:*"])
				.sprints,
		).toBe(true);
	});
});

describe("canSeeMenuEntry", () => {
	const ticketsOnly = interactionPageAccess(
		granting("tasks:read", "views:read"),
	);
	const everything = interactionPageAccess(
		granting("sprints:read", "tasks:read", "views:read"),
	);

	it("shows the Timeline and the backlog sections by their own pages", () => {
		expect(canSeeMenuEntry("timeline", ticketsOnly)).toBe(true);
		expect(canSeeMenuEntry("backlog", ticketsOnly)).toBe(true);
		expect(canSeeMenuEntry("timeline", everything)).toBe(true);
		expect(canSeeMenuEntry("backlog", everything)).toBe(true);
	});

	it("shows every sprint section by sprints:read on top of the backlog's actions", () => {
		for (const section of [
			"open_sprints",
			"planned_sprints",
			"completed_sprints",
		] as const) {
			expect(canSeeMenuEntry(section, everything)).toBe(true);
			expect(canSeeMenuEntry(section, ticketsOnly)).toBe(false);
		}
	});

	it("shows a pin only when its page is open", () => {
		expect(canSeeMenuEntry("backlog", ticketsOnly)).toBe(true);
		expect(canSeeMenuEntry("sprint:s1", ticketsOnly)).toBe(false);
		expect(canSeeMenuEntry("timeline", everything)).toBe(true);
		expect(canSeeMenuEntry("sprint:s1", everything)).toBe(true);
	});
});
