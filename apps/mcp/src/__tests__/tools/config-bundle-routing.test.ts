import type { CallToolRequest } from "@modelcontextprotocol/sdk/types.js";
import { describe, expect, it, vi } from "vitest";
import { handleToolCall, type ToolClients } from "../../tools/index.js";

function makeRequest(
	name: string,
	args: Record<string, unknown> = {},
): CallToolRequest {
	return { method: "tools/call", params: { name, arguments: args } };
}

describe("config bundle tool routing", () => {
	it("routes list_agents to the agent client", async () => {
		const agentClient = {
			listAgents: vi.fn().mockResolvedValue({ items: [], nextCursor: null }),
		};
		// Only the routed client is read for this tool call.
		const clients = { agentClient } as unknown as ToolClients;
		const result = await handleToolCall(
			makeRequest("list_agents", { projectId: "p1" }),
			clients,
		);

		expect(agentClient.listAgents).toHaveBeenCalledWith("p1", {
			search: undefined,
			cursor: undefined,
			pageSize: undefined,
		});
		expect(result.isError).toBeUndefined();
		expect(result.content[0].text).toContain("Agents:");
	});

	it("routes export_config_bundle to the config bundle client", async () => {
		const configBundleClient = {
			exportBundle: vi
				.fn()
				.mockResolvedValue({ schema: "paca.config/v1", resources: [] }),
		};
		// Only the config bundle client is read for this tool call.
		const clients = { configBundleClient } as unknown as ToolClients;
		const result = await handleToolCall(
			makeRequest("export_config_bundle", {
				projectId: "p1",
				agentIds: ["a1"],
			}),
			clients,
		);

		expect(configBundleClient.exportBundle).toHaveBeenCalledWith("p1", {
			agentIds: ["a1"],
		});
		expect(result.isError).toBeUndefined();
		expect(result.content[0].text).toContain("paca.config/v1");
	});

	it("propagates an API rejection from a bundle tool", async () => {
		const configBundleClient = {
			preview: vi.fn().mockRejectedValue(new Error("bundle is not valid")),
		};
		// Only the config bundle client is read for this tool call.
		const clients = { configBundleClient } as unknown as ToolClients;

		const result = await handleToolCall(
			makeRequest("preview_config_bundle", {
				projectId: "p1",
				bundle: "{}",
				roleIds: ["r1"],
			}),
			clients,
		);
		expect(result).toMatchObject({
			isError: true,
			content: [{ type: "text", text: expect.stringContaining("bundle is not valid") }],
		});
	});
});
