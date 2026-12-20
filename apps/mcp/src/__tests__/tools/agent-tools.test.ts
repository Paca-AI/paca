import { describe, expect, it, vi } from "vitest";
import type { PacaAPIAgentClient } from "../../api/index.js";
import {
	AGENT_TOOL_NAMES,
	getAgentTools,
	handleAgentTool,
} from "../../tools/agent-tools.js";

describe("agent tools", () => {
	it("exposes list_agents as a tool", () => {
		expect(AGENT_TOOL_NAMES.list_agents).toBe(true);
		const tools = getAgentTools();
		expect(tools.map((tool) => tool.name)).toEqual(["list_agents"]);
		expect(tools[0].inputSchema.required).toContain("projectId");
	});

	it("lists agents and formats IDs for export_config_bundle", async () => {
		const client = {
			listAgents: vi.fn().mockResolvedValue({
				items: [
					{
						id: "a1",
						name: "Triage",
						handle: "triage",
						agent_type: "llm",
						agent_scope: "project",
						member_id: "m1",
						description: "Routes new tasks",
					},
				],
				nextCursor: "c2",
				total: 3,
			}),
		} as unknown as PacaAPIAgentClient;

		const result = await handleAgentTool(
			"list_agents",
			{ projectId: "p1", search: "tri", pageSize: 10 },
			client,
		);

		expect(client.listAgents).toHaveBeenCalledWith("p1", {
			search: "tri",
			cursor: undefined,
			pageSize: 10,
		});
		const text = result.content[0].text;
		expect(text).toContain("Agents:");
		expect(text).toContain("Triage (triage)");
		expect(text).toContain("ID: a1");
		expect(text).toContain("Type: llm");
		expect(text).toContain("Scope: project");
		expect(text).toContain("Member ID: m1");
		expect(text).toContain("Routes new tasks");
		expect(text).toContain("Showing 1 of 3");
		expect(text).toContain('cursor="c2"');
	});

	it("rejects unknown fields before calling the API", async () => {
		const client = { listAgents: vi.fn() } as unknown as PacaAPIAgentClient;

		await expect(
			handleAgentTool("list_agents", { projectId: "p1", bogus: true }, client),
		).rejects.toThrow();
		expect(client.listAgents).not.toHaveBeenCalled();
	});

	it("rejects an unknown agent tool name", async () => {
		const client = { listAgents: vi.fn() } as unknown as PacaAPIAgentClient;

		await expect(handleAgentTool("nope", {}, client)).rejects.toThrow(
			"Unknown agent tool: nope",
		);
	});
});
