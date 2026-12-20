import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

// The caller's actions: workspace-wide and in the project, and whether each
// list is still loading.
const actions = vi.hoisted(() => ({
	global: [] as string[],
	project: [] as string[],
	globalLoading: false,
	projectLoading: false,
}));
// The pages the project hides, which the hook reads from the project.
const project = vi.hoisted(() => ({ hidden: [] as string[] }));

vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({
		hasPermission: (action: string) => actions.global.includes(action),
		isLoading: actions.globalLoading,
	}),
}));
vi.mock("@/hooks/use-project-permissions", () => ({
	useProjectPermissions: () => ({
		hasProjectPermission: (action: string) => actions.project.includes(action),
		isLoading: actions.projectLoading,
	}),
}));

vi.mock("@/hooks/use-hidden-pages", () => ({
	useHiddenPages: () => project.hidden,
}));

import {
	useInteractionPageAccess,
	useSprintReadAccess,
} from "./use-interaction-page-access";

const sprintAccess = () =>
	renderHook(() => useSprintReadAccess("p1")).result.current;

beforeEach(() => {
	Object.assign(actions, {
		global: [],
		project: [],
		globalLoading: false,
		projectLoading: false,
	});
	project.hidden = [];
});

describe("useInteractionPageAccess", () => {
	const pageAccess = () =>
		renderHook(() => useInteractionPageAccess("p1")).result.current;

	it("opens the pages the caller's actions allow", () => {
		actions.global = ["tasks:read"];
		actions.project = ["views:read", "sprints:read"];
		expect(pageAccess()).toEqual({
			timeline: true,
			backlog: true,
			sprints: true,
			any: true,
		});
	});

	it("closes a page the project hides", () => {
		actions.project = ["tasks:read", "views:read", "sprints:read"];
		project.hidden = ["timeline", "sprints"];
		expect(pageAccess()).toEqual({
			timeline: false,
			backlog: true,
			sprints: false,
			any: true,
		});
	});
});

describe("useSprintReadAccess", () => {
	it("shows the sprints but fetches nothing while the actions load", () => {
		for (const loading of ["globalLoading", "projectLoading"] as const) {
			actions[loading] = true;
			expect(sprintAccess()).toEqual({
				canReadSprints: true,
				mayFetchSprints: false,
				actionsLoading: true,
			});
			actions[loading] = false;
		}
	});

	it("reads the sprints with sprints:read alone, granted in either place", () => {
		actions.project = ["sprints:read"];
		expect(sprintAccess()).toEqual({
			canReadSprints: true,
			mayFetchSprints: true,
			actionsLoading: false,
		});
		actions.project = [];
		actions.global = ["sprints:read"];
		expect(sprintAccess().mayFetchSprints).toBe(true);
	});

	it("neither shows nor fetches the sprints without sprints:read", () => {
		actions.project = ["tasks:read", "views:read"];
		expect(sprintAccess()).toEqual({
			canReadSprints: false,
			mayFetchSprints: false,
			actionsLoading: false,
		});
	});

	it("reads the sprints where the sprint pages stay closed", () => {
		actions.project = ["sprints:read"];
		expect(
			renderHook(() => useInteractionPageAccess("p1")).result.current.sprints,
		).toBe(false);
		expect(sprintAccess().canReadSprints).toBe(true);
	});
});
