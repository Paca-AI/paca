import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createServer } from "../../server.js";

const initiativeId = "550e8400-e29b-41d4-a716-446655440000";
const ownerId = "550e8400-e29b-41d4-a716-446655440001";
const base = "http://paca.test/api/v1/initiatives";
const hiddenWork = { done: 0, total: 0, partial: true };
const initiative = {
	id: initiativeId,
	title: "Reduce latency",
	status: "active",
	owner: { id: ownerId, name: "Sam" },
	metric: {
		name: "Latency",
		unit: "ms",
		baseline: 200,
		target: 100,
		current: 80,
		progress: 1.2,
	},
	work: { ...hiddenWork, projects: [] },
	description: [
		{
			type: "paragraph",
			content: [{ type: "text", text: "Reduce tail latency", styles: {} }],
		},
	],
};

describe.each([false, true])("initiative tools (remote=%s)", (remote) => {
	const fetchMock = vi.fn();
	let client: Client;

	beforeEach(async () => {
		// Local servers discover plugins at startup.
		fetchMock.mockResolvedValue(
			Response.json({ success: true, data: { plugins: [] } }),
		);
		vi.stubGlobal("fetch", fetchMock);
		const server = await createServer({
			apiKey: remote ? "ory_at_test" : "pk_test",
			baseURL: "http://paca.test",
			remote,
		});
		client = new Client({ name: "test", version: "0.0.0" });
		const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
		await Promise.all([server.connect(serverSide), client.connect(clientSide)]);
		fetchMock.mockReset();
	});

	afterEach(async () => {
		await client.close();
		vi.unstubAllGlobals();
	});

	async function call(
		name: string,
		args: Record<string, unknown>,
		data: unknown,
	) {
		fetchMock.mockResolvedValueOnce(Response.json({ success: true, data }));
		const result = await client.callTool({ name, arguments: args });
		expect(result.isError).toBeFalsy();
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const [url, options] = fetchMock.mock.calls[0];
		expect(options.method).toBe("GET");
		expect(options.headers).toMatchObject(
			remote
				? { Authorization: "Bearer ory_at_test" }
				: { "X-API-Key": "pk_test" },
		);
		const [item] = result.content as { text: string }[];
		return { url, body: JSON.parse(item.text) };
	}

	it("advertises the three initiative tools as read-only", async () => {
		const { tools } = await client.listTools();
		for (const name of [
			"get_initiative",
			"list_initiatives",
			"list_initiative_tasks",
		]) {
			expect(
				tools.find((tool) => tool.name === name)?.annotations?.readOnlyHint,
			).toBe(true);
		}
	});

	it("lists one filtered page and preserves partial visibility even at zero", async () => {
		const { url, body } = await call(
			"list_initiatives",
			{ statuses: ["active", "paused"], ownerId, cursor: "a+/=", pageSize: 3 },
			{ items: [initiative], next_cursor: "more", has_more: true },
		);
		const request = new URL(url);
		expect(request.origin + request.pathname).toBe(base);
		expect(Object.fromEntries(request.searchParams)).toEqual({
			status: "active,paused",
			owner_id: ownerId,
			page_size: "3",
			cursor: "a+/=",
		});
		expect(body).toMatchObject({
			nextCursor: "more",
			items: [{ id: initiativeId, metric: { progress: 1.2 } }],
		});
		expect(body.items[0].work).toEqual(hiddenWork);
		expect(body.items[0]).not.toHaveProperty("description");
	});

	it.each([
		null,
		0,
		-0.25,
		1.2,
	])("reads by ID without listing and keeps outcome progress %s", async (progress) => {
		const metric = { ...initiative.metric, progress };
		const work = {
			done: 1,
			total: 2,
			partial: false,
			projects: [{ project_id: "p", name: "API", done: 1, total: 2 }],
		};
		const { url, body } = await call(
			"get_initiative",
			{ initiativeId },
			{ ...initiative, metric, work },
		);
		expect(url).toBe(`${base}/${initiativeId}`);
		expect(body).toMatchObject({ metric, work });
		expect(body.description).toContain("Reduce tail latency");
	});

	it("returns direct links with their project and progress, without walking subtasks", async () => {
		const task = {
			id: "t",
			key: "API-42",
			title: "Trace queries",
			project_id: "p",
			progress: { done: 1, total: 3 },
		};
		const { url, body } = await call(
			"list_initiative_tasks",
			{ initiativeId, cursor: "a/b" },
			{ items: [{ ...task, description: [] }], has_more: false },
		);
		expect(url).toBe(`${base}/${initiativeId}/tasks?page_size=50&cursor=a%2Fb`);
		expect(body).toEqual({ items: [task], nextCursor: null });
	});

	it("allows a direct lookup even when the workspace list is denied", async () => {
		fetchMock.mockResolvedValueOnce(
			Response.json({ error: "Missing initiatives:read" }, { status: 403 }),
		);
		const result = await client.callTool({
			name: "list_initiatives",
			arguments: {},
		});
		expect(result.isError).toBe(true);
		expect(JSON.stringify(result.content)).toContain("Permission denied");
		fetchMock.mockClear();
		const { url, body } = await call(
			"get_initiative",
			{ initiativeId },
			initiative,
		);
		expect(url).toBe(`${base}/${initiativeId}`);
		expect(body.work).toEqual(initiative.work);
	});

	it.each([
		["get_initiative", { initiativeId: "bad" }],
		["list_initiative_tasks", { initiativeId, pageSize: 101 }],
		["list_initiatives", { ownerId: "Sam" }],
		["list_initiatives", { statuses: ["done"] }],
		["list_initiatives", { status: "active" }],
	])("rejects invalid %s arguments before requesting data", async (name, args) => {
		const result = await client.callTool({ name, arguments: args });
		expect(result.isError).toBe(true);
		expect(fetchMock).not.toHaveBeenCalled();
	});
});
