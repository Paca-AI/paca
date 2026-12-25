import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Mock markdownToBlocknote so tests don't need a live BlockNote editor.
// toBlocks (src/api/markdown.ts) imports it on first use.
vi.mock("../../utils/converters.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("../../utils/converters.js")>();
	return {
		...actual,
		markdownToBlocknote: vi.fn((md: string) => [
			{ type: "paragraph", text: md },
		]),
		blocknoteToMarkdown: vi.fn(() => ""),
	};
});

import { PacaAPIClient } from "../../api/client.js";
import type { PacaConfig } from "../../types/index.js";

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function makeClient(overrides: Partial<PacaConfig> = {}): PacaAPIClient {
	return new PacaAPIClient({
		apiKey: "test-key",
		baseURL: "http://api.test",
		...overrides,
	});
}

function mockFetchOk(data: unknown) {
	return vi.fn().mockResolvedValueOnce({
		ok: true,
		json: async () => ({ success: true, data }),
		text: async () => JSON.stringify({ success: true, data }),
	} as unknown as Response);
}

function mockFetchError(status = 400, body = "Bad Request") {
	return vi.fn().mockResolvedValueOnce({
		ok: false,
		status,
		statusText: "Error",
		text: async () => body,
	} as unknown as Response);
}

function mockFetchNoContent() {
	return vi.fn().mockResolvedValueOnce({
		ok: true,
		status: 204,
		text: async () => "",
		json: async () => {
			throw new SyntaxError("Unexpected end of JSON input");
		},
	} as unknown as Response);
}

// ---------------------------------------------------------------------------
// Setup / teardown
// ---------------------------------------------------------------------------

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
	fetchMock = mockFetchOk(null);
	vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

// ---------------------------------------------------------------------------
// Request construction
// ---------------------------------------------------------------------------

describe("PacaAPIClient – request headers", () => {
	it("sends X-API-Key header on every request", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		const client = makeClient({ apiKey: "my-secret-key" });
		await client.listProjects();
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect((options.headers as Record<string, string>)["X-API-Key"]).toBe(
			"my-secret-key",
		);
	});

	it("never sends X-Agent-ID, even when agentId is set", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		const client = makeClient({ agentId: "agent-abc" });
		await client.listProjects();
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(
			(options.headers as Record<string, string>)["X-Agent-ID"],
		).toBeUndefined();
	});

	it("omits X-Agent-ID when agentId is not configured", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		const client = makeClient();
		await client.listProjects();
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(
			(options.headers as Record<string, string>)["X-Agent-ID"],
		).toBeUndefined();
	});
});

// ---------------------------------------------------------------------------
// SuccessEnvelope unwrapping
// ---------------------------------------------------------------------------

describe("PacaAPIClient – SuccessEnvelope unwrapping", () => {
	it("issue_list preserves cursors through the real API client", async () => {
		const fetchMock = mockFetchOk({ items: [], next_cursor: "next" });
		vi.stubGlobal("fetch", fetchMock);
		const { handleGitTool } = await import("../../tools/git-tools.js");
		const res = await handleGitTool(
			"issue_list",
			{ projectId: "p", repoId: "r", state: "all", cursor: "a+b&x" },
			makeClient(),
		);
		expect(fetchMock.mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/p/git/repositories/r/issues?state=all&cursor=a%2Bb%26x",
		);
		expect(JSON.parse(res.content[0].text)).toEqual({
			items: [],
			next_cursor: "next",
		});
	});

	it("extracts .data from a SuccessEnvelope response", async () => {
		const project = { id: "proj-1", name: "Test Project" };
		vi.stubGlobal("fetch", mockFetchOk(project));
		const client = makeClient();
		const result = await client.getProject("proj-1");
		expect(result).toEqual(project);
	});

	it("falls back to the raw response when SuccessEnvelope is absent", async () => {
		const raw = [{ id: "p1" }, { id: "p2" }];
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValueOnce({
				ok: true,
				json: async () => raw,
			} as unknown as Response),
		);
		const client = makeClient();
		const result = await client.listProjects();
		expect(result.items).toEqual(raw);
	});
});

// ---------------------------------------------------------------------------
// Error handling
// ---------------------------------------------------------------------------

describe("PacaAPIClient – error handling", () => {
	it("throws when the server returns a non-ok status", async () => {
		vi.stubGlobal("fetch", mockFetchError(404, "Not Found"));
		const client = makeClient();
		await expect(client.getProject("missing")).rejects.toThrow("404");
	});

	it("error message includes status text and body", async () => {
		vi.stubGlobal("fetch", mockFetchError(500, "Internal Server Error"));
		const client = makeClient();
		await expect(client.getProject("x")).rejects.toThrow(
			"Internal Server Error",
		);
	});

	it("resolves on 204 No Content without parsing JSON", async () => {
		vi.stubGlobal("fetch", mockFetchNoContent());
		const client = makeClient();
		await expect(client.deleteProject("proj-1")).resolves.toBeUndefined();
	});
});

// ---------------------------------------------------------------------------
// Project methods
// ---------------------------------------------------------------------------

describe("PacaAPIClient – listProjects", () => {
	const projectsPage = (items: unknown[], total: number) =>
		({
			ok: true,
			json: async () => ({
				success: true,
				data: { items, total, page: 1, page_size: 2 },
			}),
		}) as unknown as Response;

	it("asks for one page only", async () => {
		const fetchMock = vi.fn().mockResolvedValue(projectsPage([], 0));
		vi.stubGlobal("fetch", fetchMock);
		await makeClient().listProjects();
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects?page=1&page_size=50",
		);
	});

	it("hands back the next page number as the cursor, without fetching it", async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValue(projectsPage([{ id: "p1" }, { id: "p2" }], 3));
		vi.stubGlobal("fetch", fetchMock);
		const page = await makeClient().listProjects({ pageSize: 2 });
		expect(page).toEqual({
			items: [{ id: "p1" }, { id: "p2" }],
			nextCursor: "2",
			total: 3,
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
	});

	it("resumes at the page the cursor names and ends on the last page", async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValue(projectsPage([{ id: "p3" }], 3));
		vi.stubGlobal("fetch", fetchMock);
		const page = await makeClient().listProjects({ cursor: "2", pageSize: 2 });
		expect(fetchMock.mock.calls[0][0]).toContain("page=2&page_size=2");
		expect(page.nextCursor).toBeNull();
	});

	it("returns an empty page when response.items is missing", async () => {
		vi.stubGlobal("fetch", mockFetchOk({}));
		const page = await makeClient().listProjects();
		expect(page.items).toEqual([]);
		expect(page.nextCursor).toBeNull();
	});
});

describe("PacaAPIClient – getProject", () => {
	it("calls GET /api/v1/projects/:id", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "proj-1" }));
		await makeClient().getProject("proj-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1",
		);
		expect((fetch as any).mock.calls[0][1].method).toBe("GET");
	});
});

describe("PacaAPIClient – project groups", () => {
	it("returns the items of GET /api/v1/project-groups", async () => {
		const groups = [{ id: "g1", name: "A", project_count: 0, actions: [] }];
		vi.stubGlobal("fetch", mockFetchOk({ items: groups }));
		await expect(makeClient().listProjectGroups()).resolves.toEqual(groups);
		const [url] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(url).toBe("http://api.test/api/v1/project-groups");
	});

	it("sends an explicit null to PUT the project's group", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "p1" }));
		await makeClient().moveProjectToGroup("p1", null);
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/p1/group");
		expect(options.method).toBe("PUT");
		expect(JSON.parse(options.body as string)).toEqual({
			project_group_id: null,
		});
	});
});

describe("PacaAPIClient – createProject", () => {
	it("calls POST /api/v1/projects with the input body", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "new-proj" }));
		await makeClient().createProject({
			name: "New Project",
			description: "desc",
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects");
		expect(options.method).toBe("POST");
		expect(JSON.parse(options.body as string)).toMatchObject({
			name: "New Project",
		});
	});
});

describe("PacaAPIClient – updateProject", () => {
	it("calls PATCH /api/v1/projects/:id", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "proj-1" }));
		await makeClient().updateProject("proj-1", { name: "Renamed" });
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1");
		expect(options.method).toBe("PATCH");
	});
});

describe("PacaAPIClient – deleteProject", () => {
	it("calls DELETE /api/v1/projects/:id", async () => {
		vi.stubGlobal("fetch", mockFetchOk(null));
		await makeClient().deleteProject("proj-1");
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1");
		expect(options.method).toBe("DELETE");
	});
});

// ---------------------------------------------------------------------------
// Task methods
// ---------------------------------------------------------------------------

describe("PacaAPIClient – listProjectActivities", () => {
	it("sends only paging when there are no filters", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listProjectActivities("proj-1", {
			entityTypes: [],
			search: "",
		});
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/activities?page_size=50",
		);
	});

	it("sends every filter under its API name, encoded", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listProjectActivities("proj-1", {
			entityTypes: ["task", "doc"],
			actorIds: ["m1", "m2"],
			origins: ["user", "agent"],
			activityTypes: ["task.updated", "comment"],
			createdAfter: "2026-01-01T09:00:00+08:00",
			createdBefore: "2026-02-01",
			search: "a&b c",
			cursor: "x+y=",
			pageSize: 10,
		});
		const url = new URL((fetch as any).mock.calls[0][0]);
		expect(url.pathname).toBe("/api/v1/projects/proj-1/activities");
		expect(Object.fromEntries(url.searchParams)).toEqual({
			entity_type: "task,doc",
			actor_id: "m1,m2",
			origin: "user,agent",
			activity_type: "task.updated,comment",
			created_after: "2026-01-01T09:00:00+08:00",
			created_before: "2026-02-01",
			search: "a&b c",
			cursor: "x+y=",
			page_size: "10",
		});
	});

	it("returns the items and the next cursor", async () => {
		vi.stubGlobal(
			"fetch",
			mockFetchOk({ items: [{ id: "a1" }], page_size: 50, next_cursor: "n" }),
		);
		expect(await makeClient().listProjectActivities("proj-1")).toEqual({
			items: [{ id: "a1" }],
			nextCursor: "n",
		});
	});
});

describe("PacaAPIClient – listTasks", () => {
	it("calls the correct endpoint without filters", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/tasks",
		);
	});

	it("appends query params for filters", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", {
			sprintId: "sprint-1",
			statusId: "done",
			pageSize: 20,
		});
		const url = (fetch as any).mock.calls[0][0] as string;
		expect(url).toContain("sprint_id=sprint-1");
		expect(url).toContain("status_id=done");
		expect(url).toContain("page_size=20");
	});

	it("sends reporter_ids only when there are some", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", { reporterIds: ["m1", "m2"] });
		expect((fetch as any).mock.calls[0][0]).toContain("reporter_ids=m1,m2");

		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", { reporterIds: [] });
		expect((fetch as any).mock.calls[0][0]).not.toContain("reporter_ids");
	});

	it("sends the date, multi-ID, tag and story-point filters", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", {
			statusIds: ["st1", "st2"],
			assigneeIds: ["m1", "m2"],
			dueDateBefore: "2026-12-31",
			dueDateAfter: "2026-12-01",
			startDateBefore: "2026-11-30",
			startDateAfter: "2026-11-01",
			storyPointsMin: 2,
			storyPointsMax: 8,
		});
		const url = (fetch as any).mock.calls[0][0] as string;
		expect(url).toContain("status_ids=st1,st2");
		expect(url).toContain("assignee_ids=m1,m2");
		expect(url).toContain("due_date_before=2026-12-31");
		expect(url).toContain("due_date_after=2026-12-01");
		expect(url).toContain("start_date_before=2026-11-30");
		expect(url).toContain("start_date_after=2026-11-01");
		expect(url).toContain("story_points_min=2");
		expect(url).toContain("story_points_max=8");
	});

	it("sends story_points_min=0, which is a real lower bound", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", { storyPointsMin: 0 });
		expect((fetch as any).mock.calls[0][0]).toContain("story_points_min=0");
	});

	it("encodes each tag but keeps the commas between them", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", {
			tags: ["R&D", "needs review", "#urgent", "日本"],
		});
		const url = new URL((fetch as any).mock.calls[0][0] as string);
		expect(url.searchParams.get("tags")).toBe("R&D,needs review,#urgent,日本");
	});

	it("sends assignee_id=null for unassigned tasks", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", { assigneeId: null });
		expect((fetch as any).mock.calls[0][0]).toContain("assignee_id=null");
	});

	it("leaves out empty ID and tag lists", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", {
			statusIds: [],
			assigneeIds: [],
			tags: [],
		});
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/tasks",
		);
	});

	it("sends search and search_content only when a query is given", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", {
			search: "log in",
			searchContent: true,
		});
		const url = (fetch as any).mock.calls[0][0] as string;
		expect(url).toContain("search=log%20in");
		expect(url).toContain("search_content=true");

		vi.stubGlobal("fetch", mockFetchOk({ items: [] }));
		await makeClient().listTasks("proj-1", { searchContent: true });
		expect((fetch as any).mock.calls[0][0]).not.toContain("search");
	});

	it("returns nextCursor from response", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValueOnce({
				ok: true,
				json: async () => ({
					success: true,
					data: { items: [], next_cursor: "cursor-abc" },
				}),
			} as unknown as Response),
		);
		const result = await makeClient().listTasks("proj-1");
		expect(result.nextCursor).toBe("cursor-abc");
	});

	it("keeps total_count and url-encodes the cursor", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValueOnce({
				ok: true,
				json: async () => ({
					success: true,
					data: { items: [], next_cursor: null, total_count: 370 },
				}),
			} as unknown as Response),
		);
		const result = await makeClient().listTasks("proj-1", {
			cursor: "a+b/c=",
		});
		expect(result.total).toBe(370);
		expect((fetch as any).mock.calls[0][0]).toContain("cursor=a%2Bb%2Fc%3D");
	});
});

describe("PacaAPIClient – getTask", () => {
	it("calls GET /api/v1/projects/:projectId/tasks/:taskId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "task-1" }));
		await makeClient().getTask("proj-1", "task-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/tasks/task-1",
		);
	});
});

describe("PacaAPIClient – getTaskByNumber", () => {
	it("calls GET /api/v1/projects/:projectId/tasks/by-number/:number", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "task-1" }));
		await makeClient().getTaskByNumber("proj-1", 42);
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/tasks/by-number/42",
		);
	});
});

describe("PacaAPIClient – createTask", () => {
	it("calls POST /api/v1/projects/:id/tasks", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "new-task" }));
		await makeClient().createTask({
			project_id: "proj-1",
			title: "New Task",
			custom_fields: { severity: "critical" },
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/tasks");
		expect(options.method).toBe("POST");
		expect(JSON.parse(options.body as string)).toMatchObject({
			title: "New Task",
			custom_fields: { severity: "critical" },
		});
	});

	it("converts markdown description via markdownToBlocknote", async () => {
		const { markdownToBlocknote } = await import("../../utils/converters.js");
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().createTask({
			project_id: "proj-1",
			title: "Task",
			description: "**Bold**",
		});
		expect(markdownToBlocknote).toHaveBeenCalledWith("**Bold**");
	});
});

// ---------------------------------------------------------------------------
// Task – update and delete
// ---------------------------------------------------------------------------

describe("PacaAPIClient – updateTask", () => {
	it("calls PATCH /api/v1/projects/:id/tasks/:taskId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("proj-1", "t1", {
			title: "Renamed",
			custom_fields: { severity: "high" },
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/tasks/t1");
		expect(options.method).toBe("PATCH");
		expect(JSON.parse(options.body as string)).toMatchObject({
			title: "Renamed",
			custom_fields: { severity: "high" },
		});
	});

	it("converts description markdown when provided", async () => {
		const { markdownToBlocknote } = await import("../../utils/converters.js");
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("proj-1", "t1", {
			description: "**Update**",
		});
		expect(markdownToBlocknote).toHaveBeenCalledWith("**Update**");
	});

	it("sends sprint_id null to move the task to the backlog", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("proj-1", "t1", { sprint_id: null });
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(JSON.parse(options.body as string)).toEqual({ sprint_id: null });
	});

	it("sends assignee_ids [] when assignee_id is null, to unassign", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("proj-1", "t1", { assignee_id: null });
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(JSON.parse(options.body as string)).toEqual({ assignee_ids: [] });
	});

	it("sends start_date and due_date null so the dates are cleared", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("proj-1", "t1", {
			start_date: null,
			due_date: null,
		});
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(JSON.parse(options.body as string)).toEqual({
			start_date: null,
			due_date: null,
		});
	});
});

describe("PacaAPIClient – several assignees and If-Match", () => {
	it("sends assignee_ids on create and update, over assignee_id", async () => {
		const input = { assignee_id: "m0", assignee_ids: ["m1", "m2"] };
		const body = () =>
			JSON.parse((fetch as any).mock.calls[0][1].body as string);

		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().createTask({ project_id: "p", title: "T", ...input });
		expect(body().assignee_ids).toEqual(["m1", "m2"]);

		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await makeClient().updateTask("p", "t1", input);
		expect(body()).toEqual({ assignee_ids: ["m1", "m2"] });
	});

	it("sends the version as If-Match only when asked to", async () => {
		const headers = () => (fetch as any).mock.calls[0][1].headers;
		const client = makeClient({ conversationId: "c1" });

		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await client.updateTask("p", "t1", { tags: ["a"] }, { ifMatch: 7 });
		expect(headers()).toMatchObject({
			"If-Match": "7",
			"X-Paca-Conversation-Id": "c1",
			"X-API-Key": "test-key",
		});

		vi.stubGlobal("fetch", mockFetchOk({ id: "t1" }));
		await client.updateTask("p", "t1", { tags: ["a"] });
		expect(headers()).not.toHaveProperty("If-Match");
	});
});

describe("PacaAPIClient – deleteTask", () => {
	it("calls DELETE /api/v1/projects/:id/tasks/:taskId", async () => {
		vi.stubGlobal("fetch", mockFetchOk(null));
		await makeClient().deleteTask("proj-1", "t1");
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/tasks/t1");
		expect(options.method).toBe("DELETE");
	});
});

// ---------------------------------------------------------------------------
// Sprint methods
// ---------------------------------------------------------------------------

describe("PacaAPIClient – listSprints", () => {
	it("calls GET /api/v1/projects/:id/sprints", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ items: [], next_cursor: null }));
		await makeClient().listSprints("proj-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/sprints?page_size=50",
		);
	});

	it("reads one page and reports where the next one starts", async () => {
		const fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			json: async () => ({
				success: true,
				data: { items: [{ id: "s1" }], next_cursor: "c2", total_count: 4 },
			}),
		} as unknown as Response);
		vi.stubGlobal("fetch", fetchMock);
		const page = await makeClient().listSprints("proj-1", {
			cursor: "c1",
			pageSize: 1,
		});
		expect(page).toEqual({ items: [{ id: "s1" }], nextCursor: "c2", total: 4 });
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toContain("page_size=1&cursor=c1");
	});
});

describe("PacaAPIClient – getSprint", () => {
	it("calls GET /api/v1/projects/:id/sprints/:sprintId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "sprint-1" }));
		await makeClient().getSprint("proj-1", "sprint-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/sprints/sprint-1",
		);
	});
});

describe("PacaAPIClient – createSprint", () => {
	it("calls POST /api/v1/projects/:id/sprints with body", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "sprint-1" }));
		await makeClient().createSprint({
			project_id: "proj-1",
			name: "Sprint 1",
			start_date: "2024-01-01",
			end_date: "2024-01-14",
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/sprints");
		expect(options.method).toBe("POST");
		expect(JSON.parse(options.body as string)).toMatchObject({
			name: "Sprint 1",
		});
	});
});

describe("PacaAPIClient – updateSprint", () => {
	it("calls PATCH /api/v1/projects/:id/sprints/:sprintId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "sprint-1" }));
		await makeClient().updateSprint("proj-1", "sprint-1", {
			name: "Sprint 1 Updated",
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/sprints/sprint-1");
		expect(options.method).toBe("PATCH");
		expect(JSON.parse(options.body as string)).toMatchObject({
			name: "Sprint 1 Updated",
		});
	});

	it("sends goal null to clear the goal", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "sprint-1" }));
		await makeClient().updateSprint("proj-1", "sprint-1", { goal: null });
		const [, options] = (fetch as any).mock.calls[0] as [string, RequestInit];
		expect(JSON.parse(options.body as string)).toEqual({ goal: null });
	});
});

describe("PacaAPIClient – deleteSprint", () => {
	it("calls DELETE /api/v1/projects/:id/sprints/:sprintId", async () => {
		vi.stubGlobal("fetch", mockFetchOk(null));
		await makeClient().deleteSprint("proj-1", "sprint-1");
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/sprints/sprint-1");
		expect(options.method).toBe("DELETE");
	});
});

describe("PacaAPIClient – completeSprint", () => {
	it("calls POST /api/v1/projects/:id/sprints/:sprintId/complete", async () => {
		vi.stubGlobal(
			"fetch",
			mockFetchOk({ id: "sprint-1", status: "completed" }),
		);
		await makeClient().completeSprint("proj-1", "sprint-1");
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe(
			"http://api.test/api/v1/projects/proj-1/sprints/sprint-1/complete",
		);
		expect(options.method).toBe("POST");
	});
});

// ---------------------------------------------------------------------------
// Document methods
// ---------------------------------------------------------------------------

describe("PacaAPIClient – listDocuments", () => {
	it("calls GET /api/v1/projects/:id/docs without folder filter", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		await makeClient().listDocuments("proj-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/docs?page_size=50",
		);
	});

	it("appends folder_id query param when provided", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		await makeClient().listDocuments("proj-1", { folderId: "folder-1" });
		expect((fetch as any).mock.calls[0][0]).toContain("folder_id=folder-1");
	});

	it("looks a document up by exact title", async () => {
		vi.stubGlobal("fetch", mockFetchOk([]));
		await makeClient().listDocuments("proj-1", {
			folderId: "null",
			title: "API Design",
		});
		const url = (fetch as any).mock.calls[0][0] as string;
		expect(url).toContain("folder_id=null");
		expect(url).toContain("title=API+Design");
	});
});

describe("PacaAPIClient – getDocument", () => {
	it("calls GET /api/v1/projects/:id/docs/:docId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "doc-1" }));
		await makeClient().getDocument("proj-1", "doc-1");
		expect((fetch as any).mock.calls[0][0]).toBe(
			"http://api.test/api/v1/projects/proj-1/docs/doc-1",
		);
	});
});

describe("PacaAPIClient – createDocument", () => {
	it("calls POST /api/v1/projects/:id/docs with mapped body", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "doc-1" }));
		await makeClient().createDocument({
			project_id: "proj-1",
			title: "My Doc",
		});
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/docs");
		expect(options.method).toBe("POST");
		expect(JSON.parse(options.body as string)).toMatchObject({
			title: "My Doc",
		});
	});

	it("converts content markdown to blocknote when provided", async () => {
		const { markdownToBlocknote } = await import("../../utils/converters.js");
		vi.stubGlobal("fetch", mockFetchOk({ id: "doc-1" }));
		await makeClient().createDocument({
			project_id: "proj-1",
			title: "D",
			content: "# Heading",
		});
		expect(markdownToBlocknote).toHaveBeenCalledWith("# Heading");
	});
});

describe("PacaAPIClient – updateDocument", () => {
	it("calls PATCH /api/v1/projects/:id/docs/:docId", async () => {
		vi.stubGlobal("fetch", mockFetchOk({ id: "doc-1" }));
		await makeClient().updateDocument("proj-1", "doc-1", { title: "Renamed" });
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/docs/doc-1");
		expect(options.method).toBe("PATCH");
		expect(JSON.parse(options.body as string)).toMatchObject({
			title: "Renamed",
		});
	});
});

describe("PacaAPIClient – deleteDocument", () => {
	it("calls DELETE /api/v1/projects/:id/docs/:docId", async () => {
		vi.stubGlobal("fetch", mockFetchOk(null));
		await makeClient().deleteDocument("proj-1", "doc-1");
		const [url, options] = (fetch as any).mock.calls[0] as [
			string,
			RequestInit,
		];
		expect(url).toBe("http://api.test/api/v1/projects/proj-1/docs/doc-1");
		expect(options.method).toBe("DELETE");
	});
});
