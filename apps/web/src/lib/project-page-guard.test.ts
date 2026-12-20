import { QueryClient } from "@tanstack/react-query";
import { isRedirect } from "@tanstack/react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

import { redirectIfPageHidden } from "./project-page-guard";
import { PROJECT_PAGES, type ProjectPage } from "./project-pages";
import {
	resolveStartPage,
	START_PAGE_PROJECT_PAGE,
	START_PAGES,
} from "./project-start-page";

const GLOBAL_PERMISSIONS = "/users/me/global-permissions";
const PROJECT_PERMISSIONS = "/projects/p1/members/me/permissions";

/**
 * Serves project p1 with these settings (or fails to), its open sprints, and
 * the user's project actions. Nothing is granted workspace-wide.
 */
function serve(
	settings: Record<string, unknown> | "unreadable",
	{
		openSprints = [] as string[],
		actions = ["*"] as string[],
	}: { openSprints?: string[]; actions?: string[] } = {},
) {
	get.mockImplementation((url: string) => {
		if (url === GLOBAL_PERMISSIONS) {
			return Promise.resolve({ data: { data: { actions: [] } } });
		}
		if (url === PROJECT_PERMISSIONS) {
			return Promise.resolve({ data: { data: { actions } } });
		}
		if (url === "/projects/p1") {
			if (settings === "unreadable") {
				return Promise.reject(new Error("unavailable"));
			}
			return Promise.resolve({ data: { data: { id: "p1", settings } } });
		}
		const items = openSprints.map((id) => ({ id, project_id: "p1", name: id }));
		return Promise.resolve({
			data: { data: { items, total_count: items.length } },
		});
	});
}

const client = () =>
	new QueryClient({ defaultOptions: { queries: { retry: false } } });

/** Where the guard sends the page: "render", or the redirect's target. */
async function guard(page: ProjectPage, queryClient = client()) {
	try {
		await redirectIfPageHidden(queryClient, "p1", page);
		return "render";
	} catch (err) {
		if (!isRedirect(err)) throw err;
		return err.options;
	}
}

const toIndex = { to: "/projects/$projectId", params: { projectId: "p1" } };
const hiding = (...hidden: ProjectPage[]) => ({ pages: { hidden } });

beforeEach(() => {
	get.mockReset();
});

describe("redirectIfPageHidden", () => {
	it.each(
		PROJECT_PAGES,
	)("renders %s when the project hides nothing", async (page) => {
		serve({});
		expect(await guard(page)).toBe("render");
	});

	it.each(
		PROJECT_PAGES,
	)("sends a hidden %s to the project index", async (page) => {
		serve(hiding(page));
		expect(await guard(page)).toMatchObject(toIndex);
	});

	it("renders a page the project does not hide when others are hidden", async () => {
		serve(hiding("docs", "backlog"));
		expect(await guard("timeline")).toBe("render");
		expect(await guard("files")).toBe("render");
	});

	it("redirects nowhere when the project cannot be read", async () => {
		serve("unreadable");
		for (const page of PROJECT_PAGES) {
			expect(await guard(page)).toBe("render");
		}
	});

	it("only reads the permissions for a hidden Interactions page", async () => {
		serve(hiding("docs"));
		const queryClient = client();
		await guard("timeline", queryClient);
		await guard("docs", queryClient);
		expect(get.mock.calls.map(([url]) => url)).toEqual(["/projects/p1"]);
	});

	describe("when no Interactions page is left", () => {
		it("renders a hidden Timeline, where the index falls back to", async () => {
			serve(hiding("timeline", "backlog", "sprints"), { openSprints: ["s1"] });
			expect(await guard("timeline")).toBe("render");
			expect(await guard("backlog")).toMatchObject(toIndex);
			expect(await guard("sprints")).toMatchObject(toIndex);
		});

		it("renders a hidden Timeline when the rest is closed to the user", async () => {
			serve(hiding("timeline"), { actions: ["sprints:read"] });
			expect(await guard("timeline")).toBe("render");
		});
	});

	// Opening a project goes to the index, which redirects to the start page,
	// whose guard must not send it back: for any settings and permissions the
	// page the index picks renders.
	it("never sends the start page back to the index", async () => {
		const interactionPages = ["timeline", "backlog", "sprints"] as const;
		const hiddenSets = Array.from({ length: 8 }, (_, mask) =>
			interactionPages.filter((_, bit) => mask & (1 << bit)),
		);
		const roles = [
			["*"],
			["tasks:read", "views:read"],
			["sprints:read"],
			["tasks:read"],
		];
		for (const hidden of hiddenSets) {
			for (const actions of roles) {
				for (const start_page of START_PAGES) {
					for (const openSprints of [[], ["s1"]]) {
						const settings = {
							start_page,
							pages: { hidden: [...hidden, "docs", "files"] },
						};
						serve(settings, { openSprints, actions });
						const target = await resolveStartPage(client(), "p1");
						const page = START_PAGE_PROJECT_PAGE[target.page];
						const where = await guard(page);
						expect(
							where,
							`${JSON.stringify(settings)} ${actions} ${openSprints}`,
						).toBe("render");
					}
				}
			}
		}
	});
});
