import {
	afterEach,
	beforeEach,
	describe,
	expect,
	it,
	type Mock,
	vi,
} from "vitest";
import {
	PacaAPIAgentClient,
	PacaAPIConfigBundleClient,
} from "../../api/index.js";

const CONFIG = { baseURL: "https://api.example.com", apiKey: "key123" };

function okEnvelope(data: any) {
	return {
		ok: true,
		status: 200,
		statusText: "OK",
		json: async () => ({ success: true, data }),
		text: async () => "",
	};
}

function errorResponse(status = 400, body = '{"error":"bad bundle"}') {
	return {
		ok: false,
		status,
		statusText: "Bad Request",
		text: async () => body,
		json: async () => ({}),
	};
}

describe("PacaAPIConfigBundleClient", () => {
	let fetchMock: Mock;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("exports agents via POST /config-bundles/export", async () => {
		const bundle = { schema: "paca.config/v1", resources: [] };
		fetchMock.mockResolvedValue(okEnvelope(bundle));
		const client = new PacaAPIConfigBundleClient(CONFIG);

		const result = await client.exportAgents("p1", ["a1", "a2"]);

		expect(result).toEqual(bundle);
		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/config-bundles/export",
			expect.objectContaining({
				method: "POST",
				headers: expect.objectContaining({
					"Content-Type": "application/json",
					"X-API-Key": "key123",
				}),
				body: JSON.stringify({ agent_ids: ["a1", "a2"] }),
			}),
		);
	});

	it("exports automations with automation_ids", async () => {
		const bundle = { schema: "paca.config/v1", resources: [] };
		fetchMock.mockResolvedValue(okEnvelope(bundle));
		const client = new PacaAPIConfigBundleClient(CONFIG);

		await client.exportBundle("p1", {
			agentIds: ["a1"],
			automationIds: ["auto-1"],
		});

		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/config-bundles/export",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify({
					agent_ids: ["a1"],
					automation_ids: ["auto-1"],
				}),
			}),
		);
	});

	it("previews a bundle with the mapped import body", async () => {
		const preview = { can_apply: true, resources: [] };
		fetchMock.mockResolvedValue(okEnvelope(preview));
		const client = new PacaAPIConfigBundleClient(CONFIG);
		const input = {
			bundle: '{"schema":"paca.config/v1","resources":[]}',
			handle_overrides: { triage: "triage-2" },
			role_ids: ["r1"],
			default_environment_id: "e1",
		};

		const result = await client.preview("p1", input);

		expect(result).toEqual(preview);
		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/config-bundles/preview",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify(input),
			}),
		);
	});

	it("applies a bundle and returns the apply result", async () => {
		const applied = {
			agents: [{ id: "a1", handle: "triage", name: "Triage" }],
		};
		fetchMock.mockResolvedValue(okEnvelope(applied));
		const client = new PacaAPIConfigBundleClient(CONFIG);
		const input = { bundle: "{}", role_ids: ["r1"] };

		const result = await client.apply("p1", input);

		expect(result).toEqual(applied);
		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/config-bundles/apply",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify(input),
			}),
		);
	});

	it("surfaces the API error message on a rejected bundle", async () => {
		fetchMock.mockResolvedValue(errorResponse(400, '{"error":"bad bundle"}'));
		const client = new PacaAPIConfigBundleClient(CONFIG);

		await expect(client.exportAgents("p1", ["a1"])).rejects.toThrow(
			"bad bundle (HTTP 400)",
		);
	});
});

describe("PacaAPIAgentClient", () => {
	let fetchMock: Mock;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("lists agents with search and paging parameters", async () => {
		fetchMock.mockResolvedValue(
			okEnvelope({
				items: [
					{
						id: "a1",
						name: "Triage",
						handle: "triage",
						agent_type: "llm",
					},
				],
				next_cursor: "c2",
			}),
		);
		const client = new PacaAPIAgentClient(CONFIG);

		const page = await client.listAgents("p1", {
			search: "dev ops",
			pageSize: 10,
			cursor: "c1",
		});

		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/agents?search=dev%20ops&page_size=10&cursor=c1",
			expect.objectContaining({
				method: "GET",
				headers: expect.objectContaining({ "X-API-Key": "key123" }),
			}),
		);
		expect(page.items).toHaveLength(1);
		expect(page.items[0].handle).toBe("triage");
		expect(page.nextCursor).toBe("c2");
	});

	it("uses only paging parameters when search is omitted", async () => {
		fetchMock.mockResolvedValue(okEnvelope({ items: [], next_cursor: null }));
		const client = new PacaAPIAgentClient(CONFIG);

		await client.listAgents("p1");

		expect(fetchMock).toHaveBeenCalledWith(
			"https://api.example.com/api/v1/projects/p1/agents?page_size=50",
			expect.objectContaining({ method: "GET" }),
		);
	});

	it("throws the formatted API error", async () => {
		fetchMock.mockResolvedValue(errorResponse(403, '{"error":"denied"}'));
		const client = new PacaAPIAgentClient(CONFIG);

		await expect(client.listAgents("p1")).rejects.toThrow(
			"Permission denied: denied",
		);
	});
});
