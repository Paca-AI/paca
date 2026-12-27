import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../../api/index.js";
import { getAllTools, handleToolCall } from "../../tools/index.js";
import type { ToolClients } from "../../tools/tool-clients.js";

// Every tool is called with hostile strings in its string arguments, and every
// request it makes must stay on the route it was written for.
const BASE = "http://paca.test";
const ID = "5b2f9c1a-8d4e-4f6a-9b1c-2e3d4f5a6b7c";

const requests: string[] = [];

beforeEach(() => {
	requests.length = 0;
	vi.stubGlobal("fetch", async (url: string | URL) => {
		requests.push(String(url));
		return new Response(JSON.stringify({ data: { items: [], id: ID } }), {
			headers: { "Content-Type": "application/json" },
		});
	});
});
afterEach(() => vi.unstubAllGlobals());

const config = { baseURL: BASE, apiKey: "k" };
const clients: ToolClients = {
	apiClient: new api.PacaAPIClient(config),
	extendedClient: new api.PacaAPIExtendedClient(config),
	viewsClient: new api.PacaAPIViewsClient(config),
	taskExtendedClient: new api.PacaAPITaskExtendedClient(config),
	docClient: new api.PacaAPIDocClient(config),
	automationClient: new api.PacaAPIAutomationClient(config),
	conversationClient: new api.PacaAPIConversationClient(config),
	annotationClient: new api.PacaAPIAnnotationClient(config),
	agentClient: new api.PacaAPIAgentClient(config),
	configBundleClient: new api.PacaAPIConfigBundleClient(config),
};

/** Fills every declared argument; strings (other than enums) get `value`. */
function fill(schema: any, value: string): unknown {
	if (schema?.enum) return schema.enum[0];
	switch (schema?.type) {
		case "number":
		case "integer":
			return 1;
		case "boolean":
			return true;
		case "array":
			return [fill(schema.items, value)];
		case "object":
			return Object.fromEntries(
				Object.entries(schema.properties ?? {}).map(([k, v]) => [
					k,
					fill(v, value),
				]),
			);
		default:
			return value;
	}
}

async function callEveryTool(value: string): Promise<string[]> {
	for (const tool of getAllTools()) {
		// Most handlers choke on the stub answer; only what they sent matters.
		await handleToolCall(
			{
				method: "tools/call",
				params: {
					name: tool.name,
					arguments: fill(tool.inputSchema, value) as Record<string, unknown>,
				},
			},
			clients,
		).catch(() => {});
	}
	return requests.filter((u) => u.startsWith(BASE));
}

/** The path as written, without what URL parsing would do to it. */
const rawPath = (url: string) => url.slice(BASE.length).split(/[?#]/)[0];

describe("MCP tools and hostile ids", () => {
	it("keeps a slash, query or fragment inside the segment it was put in", async () => {
		const sent = await callEveryTool("x/../../victim?admin=1#frag");

		expect(sent.length).toBeGreaterThan(80);
		for (const url of sent) {
			const parsed = new URL(url);
			expect(parsed.pathname).toBe(rawPath(url));
			expect(parsed.pathname).not.toContain("/victim");
			expect(parsed.searchParams.has("admin")).toBe(false);
			expect(parsed.hash).toBe("");
		}
	});

	it.each([
		"..",
		".",
		"%2e%2e",
	])("never lets an id of %j climb out of its route", async (value) => {
		for (const url of await callEveryTool(value)) {
			expect(new URL(url).pathname).toBe(rawPath(url));
		}
	});
});
