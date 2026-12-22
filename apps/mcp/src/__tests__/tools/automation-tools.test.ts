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

describe("automation status", () => {
	const ids = { projectId: "p", automationId: "a" };
	it.each([
		"get_automation",
		"update_automation",
	])("lists the API statuses for %s", (name) => {
		const tool = getAutomationTools().find((t) => t.name === name);
		expect(tool?.inputSchema.properties?.status).toMatchObject({
			enum: ["active", "inactive"],
		});
	});

	it("pauses before graph edits without patching empty metadata", async () => {
		const client = {
			updateAutomation: vi.fn(),
			deactivateAutomation: vi.fn(),
			updateAutomationNode: vi.fn(),
			getAutomation: vi.fn().mockResolvedValue({
				automation: { id: "a", name: "test", status: "inactive" },
			}),
		};
		const result = await handleAutomationTool(
			"update_automation",
			{ ...ids, status: "inactive", nodes: { set: [{ id: "n", posX: 20 }] } },
			client as unknown as PacaAPIAutomationClient,
		);
		expect(client.updateAutomation).not.toHaveBeenCalled();
		expect(client.deactivateAutomation).toHaveBeenCalledWith("p", "a");
		expect(client.deactivateAutomation).toHaveBeenCalledBefore(
			client.updateAutomationNode,
		);
		expect(result.content[0].text).toContain("status: inactive");
	});

	it.each([
		"draft",
		"archived",
	])("rejects %s before any rename", async (status) => {
		const client = { updateAutomation: vi.fn() };
		const result = await handleAutomationTool(
			"update_automation",
			{ ...ids, status, name: "changed" },
			client as unknown as PacaAPIAutomationClient,
		);
		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("inactive");
		expect(client.updateAutomation).not.toHaveBeenCalled();
	});
});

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
		const automation = { id: "a", name: "test", status: "inactive" };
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

describe("update_automation activation", () => {
	const ids = { projectId: "p", automationId: "a" };
	function setup(status = "inactive") {
		return {
			activateAutomation: vi.fn(),
			getAutomation: vi.fn().mockResolvedValue({
				automation: { id: "a", name: "test", status },
				nodes: [],
				edges: [],
			}),
		};
	}

	it.each([
		["updateAutomationNode", { nodes: { set: [{ id: "n" }] } }],
		["removeAutomationNode", { nodes: { remove: ["n"] } }],
		["addAutomationEdge", { edges: { add: [{ source: "n", target: "m" }] } }],
		["removeAutomationEdge", { edges: { remove: ["e"] } }],
	] as const)("skips activation if %s fails", async (method, edits) => {
		const client = {
			...setup(),
			[method]: vi.fn().mockRejectedValue(new Error("invalid edit")),
		};
		const result = await handleAutomationTool(
			"update_automation",
			{ ...ids, status: "active", ...edits },
			client as unknown as PacaAPIAutomationClient,
		);
		expect(client.activateAutomation).not.toHaveBeenCalled();
		expect(result.content[0].text).toContain("Activation skipped");
		expect(result.content[0].text).toContain("invalid edit");
	});

	it("does not report a skipped activation when editing an active graph without a status", async () => {
		const client = setup("active");
		const result = await handleAutomationTool(
			"update_automation",
			{ ...ids, nodes: { set: [{ ref: "missing-type" }] } },
			client as unknown as PacaAPIAutomationClient,
		);
		expect(result.content[0].text).toContain("status: active");
		expect(result.content[0].text).toContain("missing-type");
		expect(result.content[0].text).not.toContain("Activation skipped");
	});

	it("activates after successful edits", async () => {
		const client = { ...setup("active"), removeAutomationEdge: vi.fn() };
		await handleAutomationTool(
			"update_automation",
			{ ...ids, status: "active", edges: { remove: ["e"] } },
			client as unknown as PacaAPIAutomationClient,
		);
		expect(client.removeAutomationEdge).toHaveBeenCalledBefore(
			client.activateAutomation,
		);
		expect(client.activateAutomation).toHaveBeenCalledWith("p", "a");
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

	// Copied from services/api/internal/domain/automation/entity.go
	// (ValidBuiltinTriggerTypes / ValidBuiltinActionTypes).
	const GO_TRIGGER_TYPES = [
		"status_changed",
		"task_created",
		"assignee_changed",
		"priority_changed",
		"tag_added",
		"field_changed",
		"comment_added",
		"link_added",
		"attachment_added",
		"child_changed",
		"due_date_reached",
		"predecessor_done",
		"cron",
		"api_trigger",
		"sprint_created",
		"sprint_started",
		"sprint_completed",
		"sprint_deleted",
	];
	const GO_ACTION_TYPES = [
		"update_task",
		"create_task",
		"add_comment",
		"notify",
		"link_task",
		"trigger_ai_agent",
		"call_api",
		"wait",
		"update_sprint",
		"complete_sprint",
	];
	const nodeProps = () =>
		(
			create?.inputSchema.properties?.nodes as {
				items: { properties: Record<string, { description?: string }> };
			}
		).items.properties;

	it("lists every built-in trigger and action type in the type description", () => {
		const desc = nodeProps().type.description ?? "";
		for (const t of [...GO_TRIGGER_TYPES, ...GO_ACTION_TYPES]) {
			expect(desc).toContain(t);
		}
	});

	it("documents sprint trigger, wait and sprint action configs", () => {
		const desc = nodeProps().config.description ?? "";
		expect(desc).toContain(
			"sprint_id?} for sprint_created / sprint_started / sprint_completed / sprint_deleted",
		);
		expect(desc).toContain("wait_minutes");
		expect(desc).toContain("sprint_update");
		expect(desc).toContain("move_to_sprint_id");
	});

	it("names every task-less action in NodeRequiresTask", () => {
		const desc = nodeProps().config.description ?? "";
		expect(desc).toContain(
			"call_api, trigger_ai_agent, wait, update_sprint and complete_sprint",
		);
	});

	it("points create_automation at the nodes type/config descriptions", () => {
		expect(create?.description).not.toContain(
			"get_automation's tool description",
		);
		expect(create?.description).toContain("`type` and `config` descriptions");
	});

	it("uses only action types the API accepts in the create example", () => {
		const example = create?.description?.match(/kind:'action', type:'(\w+)'/);
		expect(example?.[1]).toBe("update_task");
	});
});
