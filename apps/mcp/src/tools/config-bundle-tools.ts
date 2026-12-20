import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import {
	CONFIG_BUNDLE_MAX_BYTES,
	type PacaAPIConfigBundleClient,
} from "../api/index.js";
import {
	formatApplyResult,
	formatPreview,
	toImportInput,
} from "./config-bundle-format.js";

export const CONFIG_BUNDLE_TOOL_NAMES: Record<string, true> = {
	export_config_bundle: true,
	preview_config_bundle: true,
	apply_config_bundle: true,
};

const PROJECT_ID_DESC =
	"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.";

const BUNDLE_DESC =
	"Raw paca.config/v1 JSON text, at most 1 MiB. Use export_config_bundle to produce one.";
const ROLES_DESC =
	"The project roles the imported agents receive (at least one when the bundle contains agents). Use list_project_roles to get role IDs the caller may assign.";
const OVERRIDES_DESC =
	"Map of source handle to new handle, applied before the collision check. Use it to resolve handle conflicts reported by preview_config_bundle.";
const ENVIRONMENT_DESC =
	"UUID of a static environment in the destination project. Required when the bundle contains provider_cli agents.";

const ExportBundleSchema = z
	.object({
		projectId: z.string().min(1),
		agentIds: z.array(z.string().min(1)).min(1).max(50).optional(),
		automationIds: z.array(z.string().min(1)).min(1).max(50).optional(),
	})
	.strict()
	.refine(
		(value) =>
			(value.agentIds?.length ?? 0) + (value.automationIds?.length ?? 0) > 0,
		{ message: "provide at least one agentId or automationId" },
	);

const ImportBundleSchema = z
	.object({
		projectId: z.string().min(1),
		bundle: z
			.string()
			.min(1)
			.refine(
				(value) => Buffer.byteLength(value, "utf8") <= CONFIG_BUNDLE_MAX_BYTES,
				{ message: "bundle must be at most 1 MiB" },
			),
		roleIds: z.array(z.string().min(1)).optional().default([]),
		handleOverrides: z.record(z.string(), z.string()).optional(),
		defaultEnvironmentId: z.string().min(1).optional(),
	})
	.strict();

function importInputProperties() {
	return {
		projectId: { type: "string", description: PROJECT_ID_DESC },
		bundle: { type: "string", description: BUNDLE_DESC },
		roleIds: {
			type: "array",
			items: { type: "string" },
			description: ROLES_DESC,
		},
		handleOverrides: {
			type: "object",
			additionalProperties: { type: "string" },
			description: OVERRIDES_DESC,
		},
		defaultEnvironmentId: { type: "string", description: ENVIRONMENT_DESC },
	};
}

const IMPORT_REQUIRED = ["projectId", "bundle"] as const;

/** Returns the configuration bundle import/export tools. */
export function getConfigBundleTools(): Tool[] {
	return [
		{
			name: "export_config_bundle",
			description:
				"Export one or more agents and/or Automations of a project as a paca.config/v1 configuration bundle (JSON). The bundle carries configuration only: prompts, model settings, limits, enabled MCP servers, inline skills, env var names and Automation graphs. Automations that depend on a selected agent travel with it, and selecting an Automation pulls in the Agents it references. Secrets never travel: env values, API keys, webhook tokens and outbound call payloads are omitted and must be entered again on import. Use list_agents to get agent IDs.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					agentIds: {
						type: "array",
						items: { type: "string" },
						minItems: 1,
						maxItems: 50,
						description:
							"Agent UUIDs to export. Use list_agents to get them. Provide agentIds, automationIds, or both.",
					},
					automationIds: {
						type: "array",
						items: { type: "string" },
						minItems: 1,
						maxItems: 50,
						description:
							"Automation UUIDs to export (use get_automation without automationId to list them). Referenced Agents are included automatically.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "preview_config_bundle",
			description:
				"Validate a paca.config/v1 bundle and report what importing it would do, without writing anything. Checks the bundle schema, agent handle conflicts, destination model availability, environment requirements and parallelism, Automation graph structure and references, and warns about MCP servers, custom LLM endpoints, missing LLM keys, call_api outbound requests and inactive Automation nodes. Fix every error before calling apply_config_bundle; preview reports can_apply false while errors or handle conflicts remain. Role assignability is checked at apply: an invalid or unassignable role can pass preview and is refused there. roleIds is required only when the bundle contains agents.",
			inputSchema: {
				type: "object",
				properties: importInputProperties(),
				required: [...IMPORT_REQUIRED],
			},
		},
		{
			name: "apply_config_bundle",
			description:
				"Import a paca.config/v1 bundle into a project in one transaction, creating new agents and Automations and never updating existing ones. Automations are always created inactive and must be activated later. Call preview_config_bundle first and only apply when it reports can_apply true. Returns the created agent and Automation IDs, plus secrets and LLM keys that must be set on the destination. Roles are never mapped from the source bundle: imported agents receive only the roleIds passed here.",
			inputSchema: {
				type: "object",
				properties: importInputProperties(),
				required: [...IMPORT_REQUIRED],
			},
		},
	];
}

/** Handles configuration bundle tool calls. */
export async function handleConfigBundleTool(
	name: string,
	args: unknown,
	client: PacaAPIConfigBundleClient,
): Promise<any> {
	switch (name) {
		case "export_config_bundle": {
			const { projectId, agentIds, automationIds } =
				ExportBundleSchema.parse(args);
			const bundle = await client.exportBundle(projectId, {
				...(agentIds ? { agentIds } : {}),
				...(automationIds ? { automationIds } : {}),
			});
			return {
				content: [
					{
						type: "text",
						text: `Configuration bundle (paca.config/v1):\n\n${JSON.stringify(bundle, null, 2)}`,
					},
				],
			};
		}
		case "preview_config_bundle": {
			const { projectId, ...rest } = ImportBundleSchema.parse(args);
			const preview = await client.preview(projectId, toImportInput(rest));
			return {
				content: [{ type: "text", text: formatPreview(preview) }],
			};
		}
		case "apply_config_bundle": {
			const { projectId, ...rest } = ImportBundleSchema.parse(args);
			const result = await client.apply(projectId, toImportInput(rest));
			return {
				content: [{ type: "text", text: formatApplyResult(result) }],
			};
		}
		default:
			throw new Error(`Unknown config bundle tool: ${name}`);
	}
}
