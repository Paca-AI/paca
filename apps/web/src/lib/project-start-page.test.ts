import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

import { parseStartPage, resolveStartPage } from "./project-start-page";

const sprint = (id: string) => ({ id, project_id: "p1", name: id });

type Actions = string[] | "unreadable";

/**
 * Serves GET /projects/p1 with the given settings, its open sprints, and the
 * user's actions: workspace-wide and in the project. By default the project
 * grants everything.
 */
function serve(
	settings: Record<string, unknown> | "unreadable",
	openSprints: ReturnType<typeof sprint>[] | "unreadable" = [],
	{
		global = [] as Actions,
		project = ["*"] as Actions,
	}: { global?: Actions; project?: Actions } = {},
) {
	get.mockImplementation((url: string) => {
		const actions =
			url === GLOBAL_PERMISSIONS
				? global
				: url === PROJECT_PERMISSIONS
					? project
					: undefined;
		if (actions !== undefined) {
			if (actions === "unreadable") {
				return Promise.reject(new Error("unavailable"));
			}
			return Promise.resolve({ data: { data: { actions } } });
		}
		const body = url === "/projects/p1" ? settings : openSprints;
		if (body === "unreadable") return Promise.reject(new Error("forbidden"));
		return Promise.resolve({
			data: {
				data:
					url === "/projects/p1"
						? { id: "p1", settings: body }
						: { items: body, total_count: (body as unknown[]).length },
			},
		});
	});
}

const GLOBAL_PERMISSIONS = "/users/me/global-permissions";
const PROJECT_PERMISSIONS = "/projects/p1/members/me/permissions";

/** The reads made other than of the user's actions. */
const dataReads = () =>
	get.mock.calls
		.map(([url]) => url as string)
		.filter((url) => url !== GLOBAL_PERMISSIONS && url !== PROJECT_PERMISSIONS);

const resolve = () =>
	resolveStartPage(
		new QueryClient({ defaultOptions: { queries: { retry: false } } }),
		"p1",
	);

beforeEach(() => {
	get.mockReset();
});

describe("parseStartPage", () => {
	it("reads the page the settings name", () => {
		expect(parseStartPage({ start_page: "sprint" })).toBe("sprint");
		expect(parseStartPage({ start_page: "backlog" })).toBe("backlog");
	});

	it("falls back to Timeline when unset or unknown", () => {
		expect(parseStartPage(undefined)).toBe("timeline");
		expect(parseStartPage({})).toBe("timeline");
		expect(parseStartPage({ start_page: "board" })).toBe("timeline");
		expect(parseStartPage({ start_page: 1 })).toBe("timeline");
	});
});

describe("resolveStartPage", () => {
	it("opens Timeline for a project that never chose, without listing sprints", async () => {
		serve({});
		expect(await resolve()).toEqual({ page: "timeline" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("opens the backlog when the project asks for it", async () => {
		serve({ start_page: "backlog" });
		expect(await resolve()).toEqual({ page: "backlog" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("opens the first open sprint", async () => {
		serve({ start_page: "sprint" }, [sprint("s1"), sprint("s2")]);
		expect(await resolve()).toEqual({ page: "sprint", sprintId: "s1" });
		expect(get).toHaveBeenCalledWith("/projects/p1/sprints", {
			params: expect.objectContaining({ status: "active" }),
		});
	});

	it("opens the backlog while no sprint is open", async () => {
		serve({ start_page: "sprint" }, []);
		expect(await resolve()).toEqual({ page: "backlog" });
	});

	it("opens the backlog when the sprints cannot be listed", async () => {
		serve({ start_page: "sprint" }, "unreadable");
		expect(await resolve()).toEqual({ page: "backlog" });
	});

	it("opens Timeline when the project cannot be read", async () => {
		serve("unreadable");
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("does not retry a failed read, so the project opens at once", async () => {
		// The app's client retries failed reads with a growing delay.
		const retrying = () =>
			new QueryClient({
				defaultOptions: { queries: { retry: 3, retryDelay: 0 } },
			});

		serve({ start_page: "sprint" }, "unreadable");
		expect(await resolveStartPage(retrying(), "p1")).toEqual({
			page: "backlog",
		});
		expect(dataReads()).toHaveLength(2);

		get.mockReset();
		serve("unreadable");
		expect(await resolveStartPage(retrying(), "p1")).toEqual({
			page: "timeline",
		});
		expect(dataReads()).toHaveLength(1);
	});
});

describe("resolveStartPage with the user's permissions", () => {
	const ticketsOnly = { project: ["tasks:read", "tasks:write", "views:read"] };
	const sprintsOnly = { project: ["sprints:read"] };

	it("opens the start page the user may open", async () => {
		serve({ start_page: "backlog" }, [], ticketsOnly);
		expect(await resolve()).toEqual({ page: "backlog" });
	});

	it("opens Timeline in place of a sprint the user may not read", async () => {
		serve({ start_page: "sprint" }, [sprint("s1")], ticketsOnly);
		expect(await resolve()).toEqual({ page: "timeline" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("does not open a sprint for a user who may read only the sprints", async () => {
		serve({ start_page: "sprint" }, [sprint("s1")], sprintsOnly);
		expect(await resolve()).toEqual({ page: "timeline" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("opens Timeline when the user may open none of the pages", async () => {
		serve({ start_page: "backlog" }, [], sprintsOnly);
		expect(await resolve()).toEqual({ page: "timeline" });
		serve({ start_page: "sprint" }, [], { project: [] });
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("does not open a sprint for a user who may not read the views", async () => {
		serve({ start_page: "sprint" }, [sprint("s1")], {
			project: ["sprints:read", "tasks:read"],
		});
		expect(await resolve()).toEqual({ page: "timeline" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("counts actions granted workspace-wide and in the project together", async () => {
		serve({ start_page: "sprint" }, [sprint("s1")], {
			global: ["tasks:read"],
			project: ["views:read"],
		});
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("honours wildcard grants", async () => {
		serve({ start_page: "sprint" }, [sprint("s1")], {
			project: ["sprints:*", "tasks:*", "views:*"],
		});
		expect(await resolve()).toEqual({ page: "sprint", sprintId: "s1" });
	});

	it.each([
		"global",
		"project",
	] as const)("goes where it did before when the %s actions cannot be read", async (which) => {
		serve({ start_page: "backlog" }, [], {
			...sprintsOnly,
			[which]: "unreadable",
		});
		expect(await resolve()).toEqual({ page: "backlog" });
		serve({ start_page: "sprint" }, [], { [which]: "unreadable" });
		expect(await resolve()).toEqual({ page: "backlog" });
	});
});

describe("resolveStartPage with pages the project hides", () => {
	const hiding = (...hidden: string[]) => ({ pages: { hidden } });

	it("skips a hidden start page, as it would one the user may not open", async () => {
		serve({ ...hiding("backlog"), start_page: "backlog" });
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("skips a hidden Timeline", async () => {
		serve(hiding("timeline"));
		expect(await resolve()).toEqual({ page: "backlog" });
		serve(hiding("timeline", "backlog"), [sprint("s1")]);
		expect(await resolve()).toEqual({ page: "sprint", sprintId: "s1" });
	});

	it("does not open the backlog for a sprint start page when the backlog is hidden", async () => {
		serve({ ...hiding("backlog"), start_page: "sprint" }, []);
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("skips hidden sprints without listing them", async () => {
		serve({ ...hiding("sprints"), start_page: "sprint" }, [sprint("s1")]);
		expect(await resolve()).toEqual({ page: "timeline" });
		expect(dataReads()).toEqual(["/projects/p1"]);
	});

	it("hides pages from admins too", async () => {
		serve(hiding("timeline"), [], { global: ["*"], project: ["*"] });
		expect(await resolve()).toEqual({ page: "backlog" });
	});

	it("opens Timeline when every Interactions page is hidden or closed", async () => {
		serve(hiding("timeline", "backlog", "sprints"), [sprint("s1")]);
		expect(await resolve()).toEqual({ page: "timeline" });
		serve(hiding("timeline"), [], { project: ["sprints:read"] });
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("never opens on Docs or Files, hidden or not", async () => {
		serve({ ...hiding("docs", "files"), start_page: "docs" });
		expect(await resolve()).toEqual({ page: "timeline" });
	});

	it("ignores an unknown hidden value", async () => {
		serve({ pages: { hidden: "timeline" } });
		expect(await resolve()).toEqual({ page: "timeline" });
	});
});
