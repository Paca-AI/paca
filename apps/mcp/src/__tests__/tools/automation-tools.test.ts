import { describe, expect, it, vi } from "vitest";
import type { PacaAPIAutomationClient } from "../../api/index.js";
import {
	getAutomationTools,
	handleAutomationTool,
} from "../../tools/automation-tools.js";

const config = {
	branches: [
		{
			handle: "ready",
			tree: {
				op: "and",
				children: [
					{ field: "title", operator: "contains", value: "review" },
					{
						op: "not",
						children: [
							{ field: "tags", operator: "contains", value: "blocked" },
						],
					},
				],
			},
		},
	],
};

describe("compound conditions", () => {
	it("exposes the group format on both node inputs", () => {
		const tools = getAutomationTools();
		const items = {
			properties: {
				config: { description: expect.stringContaining("children") },
			},
		};
		const create = tools.find((tool) => tool.name === "create_automation");
		const update = tools.find((tool) => tool.name === "update_automation");
		expect(create?.inputSchema.properties?.nodes).toMatchObject({ items });
		expect(update?.inputSchema.properties?.nodes).toMatchObject({
			properties: { set: { items } },
		});
	});

	it("passes nested comparisons through create, read and update", async () => {
		const node = { kind: "condition", type: "condition", config };
		const automation = { id: "a", name: "test", status: "draft" };
		const client = {
			createAutomation: vi.fn().mockResolvedValue(automation),
			addAutomationNode: vi.fn().mockResolvedValue({ id: "n" }),
			getAutomation: vi.fn().mockResolvedValue({
				automation,
				nodes: [{ ...node, id: "n" }],
				edges: [],
			}),
			updateAutomationNode: vi.fn(),
		} as unknown as PacaAPIAutomationClient;
		await handleAutomationTool(
			"create_automation",
			{ projectId: "p", name: "test", nodes: [node] },
			client,
		);
		expect(client.addAutomationNode).toHaveBeenCalledWith(
			"p",
			"a",
			expect.objectContaining(node),
		);
		const ids = { projectId: "p", automationId: "a" };
		const result = await handleAutomationTool("get_automation", ids, client);
		expect(result.content[0].text).toContain(JSON.stringify(config));
		await handleAutomationTool(
			"update_automation",
			{ ...ids, nodes: { set: [{ id: "n", config }] } },
			client,
		);
		expect(client.updateAutomationNode).toHaveBeenCalledWith(
			"p",
			"a",
			"n",
			expect.objectContaining({ config }),
		);
	});
});

describe("tools/list schemas", () => {
	const tools = getAutomationTools();
	const create = tools.find((t) => t.name === "create_automation");
	const update = tools.find((t) => t.name === "update_automation");
	const edgeItems = [
		(create?.inputSchema.properties?.edges as { items?: unknown })?.items,
		(
			update?.inputSchema.properties?.edges as {
				properties: { add: { items?: unknown } };
			}
		)?.properties.add.items,
	];

	it("describes edge items so agents know the field names", () => {
		for (const items of edgeItems) {
			expect(items).toMatchObject({
				properties: {
					source: { type: "string" },
					sourceHandle: { type: "string" },
					target: { type: "string" },
				},
				required: ["source", "target"],
			});
		}
	});

	it("documents node type and config vocabulary in the listed schema", () => {
		const items = (
			create?.inputSchema.properties?.nodes as {
				items: { properties: Record<string, { description?: string }> };
			}
		).items;
		expect(items.properties.type.description).toContain("update_task");
		expect(items.properties.config.description).toContain("assignee_ids");
	});

	it("uses only action types the API accepts in the create example", () => {
		const example = create?.description?.match(/kind:'action', type:'(\w+)'/);
		expect(example?.[1]).toBe("update_task");
	});
});
