import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

import { parseStartPage, resolveStartPage } from "./project-start-page";

const sprint = (id: string) => ({ id, project_id: "p1", name: id });

/** Serves GET /projects/p1 with the given settings, and its open sprints. */
function serve(
	settings: Record<string, unknown> | "unreadable",
	openSprints: ReturnType<typeof sprint>[] | "unreadable" = [],
) {
	get.mockImplementation((url: string) => {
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
		expect(get).toHaveBeenCalledTimes(1);
	});

	it("opens the backlog when the project asks for it", async () => {
		serve({ start_page: "backlog" });
		expect(await resolve()).toEqual({ page: "backlog" });
		expect(get).toHaveBeenCalledTimes(1);
	});

	it("opens the first open sprint", async () => {
		serve({ start_page: "sprint" }, [sprint("s1"), sprint("s2")]);
		expect(await resolve()).toEqual({ page: "sprint", sprintId: "s1" });
		expect(get).toHaveBeenLastCalledWith("/projects/p1/sprints", {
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
		expect(get).toHaveBeenCalledTimes(2);

		get.mockReset();
		serve("unreadable");
		expect(await resolveStartPage(retrying(), "p1")).toEqual({
			page: "timeline",
		});
		expect(get).toHaveBeenCalledTimes(1);
	});
});
