import { describe, expect, it, vi } from "vitest";
import {
	CONFIG_BUNDLE_MAX_BYTES,
	type PacaAPIConfigBundleClient,
} from "../../api/index.js";
import {
	CONFIG_BUNDLE_TOOL_NAMES,
	getConfigBundleTools,
	handleConfigBundleTool,
} from "../../tools/config-bundle-tools.js";

const BUNDLE = {
	schema: "paca.config/v1",
	resources: [{ key: "agent/triage", kind: "agent", spec: {} }],
	secrets_required: ["agent/triage.env.API_KEY"],
};

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		exportBundle: vi.fn().mockResolvedValue(BUNDLE),
		preview: vi.fn().mockResolvedValue({ can_apply: true, resources: [] }),
		apply: vi.fn().mockResolvedValue({ agents: [] }),
		...overrides,
	} as unknown as PacaAPIConfigBundleClient;
}

describe("config bundle tools", () => {
	it("exposes the three bundle tools with roleIds optional", () => {
		expect(CONFIG_BUNDLE_TOOL_NAMES.export_config_bundle).toBe(true);
		expect(CONFIG_BUNDLE_TOOL_NAMES.preview_config_bundle).toBe(true);
		expect(CONFIG_BUNDLE_TOOL_NAMES.apply_config_bundle).toBe(true);
		const tools = getConfigBundleTools();
		expect(tools.map((tool) => tool.name)).toEqual([
			"export_config_bundle",
			"preview_config_bundle",
			"apply_config_bundle",
		]);
		for (const name of ["preview_config_bundle", "apply_config_bundle"]) {
			const tool = tools.find((t) => t.name === name);
			expect(tool?.inputSchema.required).toEqual(["projectId", "bundle"]);
		}
		const exportTool = tools.find((t) => t.name === "export_config_bundle");
		expect(exportTool?.inputSchema.required).toEqual(["projectId"]);
	});

	it("exports with agent_ids or automation_ids and returns the bundle JSON", async () => {
		const client = makeClient();

		const result = await handleConfigBundleTool(
			"export_config_bundle",
			{ projectId: "p1", agentIds: ["a1", "a2"] },
			client,
		);

		expect(client.exportBundle).toHaveBeenCalledWith("p1", {
			agentIds: ["a1", "a2"],
		});
		const text = result.content[0].text;
		expect(text).toContain("paca.config/v1");
		expect(text).toContain('"agent/triage"');
		expect(text).toContain("agent/triage.env.API_KEY");

		await handleConfigBundleTool(
			"export_config_bundle",
			{ projectId: "p1", automationIds: ["auto-1"] },
			client,
		);
		expect(client.exportBundle).toHaveBeenLastCalledWith("p1", {
			automationIds: ["auto-1"],
		});
	});

	it("previews with camelCase inputs mapped to the API body", async () => {
		const client = makeClient({
			preview: vi.fn().mockResolvedValue({
				can_apply: false,
				resources: [
					{
						key: "agent/triage",
						handle: "triage",
						action: "create",
						handle_conflict: true,
						warnings: ["rename the handle"],
						errors: ["handle is taken"],
					},
				],
				secrets_required: ["agent/triage.env.API_KEY"],
				warnings: ["mcp command runs shell"],
				errors: ["role missing"],
			}),
		});
		const bundle = JSON.stringify(BUNDLE);

		const result = await handleConfigBundleTool(
			"preview_config_bundle",
			{
				projectId: "p1",
				bundle,
				roleIds: ["r1"],
				handleOverrides: { triage: "triage-2" },
				defaultEnvironmentId: "e1",
			},
			client,
		);

		expect(client.preview).toHaveBeenCalledWith("p1", {
			bundle,
			role_ids: ["r1"],
			handle_overrides: { triage: "triage-2" },
			default_environment_id: "e1",
		});
		const text = result.content[0].text;
		expect(text).toContain("Can apply: no");
		expect(text).toContain("HANDLE CONFLICT");
		expect(text).toContain("handle is taken");
		expect(text).toContain("mcp command runs shell");
		expect(text).toContain("Secrets required: agent/triage.env.API_KEY");
	});

	it("previews a null resources list without crashing", async () => {
		const client = makeClient({
			preview: vi.fn().mockResolvedValue({
				can_apply: false,
				resources: null,
				errors: ["schema must be paca.config/v1"],
			}),
		});

		const result = await handleConfigBundleTool(
			"preview_config_bundle",
			{ projectId: "p1", bundle: "{}", roleIds: ["r1"] },
			client,
		);

		const text = result.content[0].text;
		expect(text).toContain("validation failed before resources");
		expect(text).toContain("schema must be paca.config/v1");
	});

	it("applies and reports created agents plus secrets and LLM keys", async () => {
		const client = makeClient({
			apply: vi.fn().mockResolvedValue({
				agents: [{ id: "new-a1", handle: "triage", name: "Triage" }],
				automations: [{ id: "new-auto", name: "Notify-Triage" }],
				secrets_required: ["agent/triage.env.API_KEY"],
				llm_key_required: ["anthropic"],
			}),
		});

		const result = await handleConfigBundleTool(
			"apply_config_bundle",
			{ projectId: "p1", bundle: "{}", roleIds: ["r1"] },
			client,
		);

		expect(client.apply).toHaveBeenCalledWith("p1", {
			bundle: "{}",
			role_ids: ["r1"],
		});
		const text = result.content[0].text;
		expect(text).toContain("Configuration bundle applied.");
		expect(text).toContain("Triage (triage) - ID: new-a1");
		expect(text).toContain("Automations created (inactive):");
		expect(text).toContain("Notify-Triage - ID: new-auto");
		expect(text).toContain("Secrets required: agent/triage.env.API_KEY");
		expect(text).toContain("LLM API keys required: anthropic");
	});

	it("reports an apply with no created agents", async () => {
		const client = makeClient({
			apply: vi.fn().mockResolvedValue({ agents: null }),
		});

		const result = await handleConfigBundleTool(
			"apply_config_bundle",
			{ projectId: "p1", bundle: "{}", roleIds: ["r1"] },
			client,
		);

		expect(result.content[0].text).toContain("Agents created: none");
	});

	it("rejects a bundle larger than the API cap before calling the API", async () => {
		const client = makeClient();
		const tooLarge = "x".repeat(CONFIG_BUNDLE_MAX_BYTES + 1);

		await expect(
			handleConfigBundleTool(
				"preview_config_bundle",
				{ projectId: "p1", bundle: tooLarge, roleIds: ["r1"] },
				client,
			),
		).rejects.toThrow("at most 1 MiB");
		expect(client.preview).not.toHaveBeenCalled();
	});

	it("allows preview without roles and rejects empty exports and unknown fields", async () => {
		const client = makeClient();

		await handleConfigBundleTool(
			"preview_config_bundle",
			{ projectId: "p1", bundle: "{}" },
			client,
		);
		expect(client.preview).toHaveBeenCalledWith("p1", {
			bundle: "{}",
			role_ids: [],
		});
		await expect(
			handleConfigBundleTool(
				"export_config_bundle",
				{ projectId: "p1" },
				client,
			),
		).rejects.toThrow("at least one");
		await expect(
			handleConfigBundleTool(
				"export_config_bundle",
				{ projectId: "p1", agentIds: ["a1"], extra: true },
				client,
			),
		).rejects.toThrow();
		expect(client.exportBundle).not.toHaveBeenCalled();
	});
});
