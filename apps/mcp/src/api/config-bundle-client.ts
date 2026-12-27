import type { PacaConfig, SuccessEnvelope } from "../types/index.js";
import { apiPath } from "../utils/api-path.js";
import { formatApiRequestError } from "../utils/index.js";
import { authHeader } from "./auth-header.js";

/** Cap on a bundle's UTF-8 size, matching the API's 1 MiB request limit. */
export const CONFIG_BUNDLE_MAX_BYTES = 1 << 20;

export interface ConfigBundleEnvVar {
	key: string;
	required?: boolean;
}

export interface ConfigBundleMCPServer {
	name: string;
	type: string;
	command?: string;
	args?: string[];
	url?: string;
	env?: ConfigBundleEnvVar[];
}

export interface ConfigBundleSkill {
	name: string;
	content: string;
}

export interface ConfigBundleLimits {
	parallelism?: number;
	max_iterations?: number;
	timeout_minutes?: number;
}

export interface ConfigBundleAgentSpec {
	name: string;
	handle: string;
	agent_type: string;
	cli_provider?: string;
	cli_model?: string;
	llm_provider?: string;
	llm_model?: string;
	llm_base_url?: string;
	system_prompt?: string;
	limits?: ConfigBundleLimits;
	mcp_servers?: ConfigBundleMCPServer[];
	skills?: ConfigBundleSkill[];
	env_vars?: ConfigBundleEnvVar[];
	role_names?: string[];
}

export interface ConfigBundleAutomationNode {
	key: string;
	kind: string;
	type: string;
	config?: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface ConfigBundleAutomationEdge {
	from: string;
	to: string;
	source_handle?: string;
}

export interface ConfigBundleAutomationSpec {
	name: string;
	description?: string;
	nodes?: ConfigBundleAutomationNode[];
	edges?: ConfigBundleAutomationEdge[];
}

export interface ConfigBundleResource {
	key: string;
	kind: string;
	spec: ConfigBundleAgentSpec | ConfigBundleAutomationSpec;
}

export interface ConfigBundle {
	schema: string;
	source?: { instance?: string; project?: string; exported_at?: string };
	resources: ConfigBundleResource[];
	references?: { from: string; to: string }[];
	secrets_required?: string[];
}

export interface ConfigBundleImportInput {
	bundle: string;
	handle_overrides?: Record<string, string>;
	role_ids: string[];
	default_environment_id?: string;
}

export interface ConfigBundleResourcePreview {
	key: string;
	kind?: string;
	name?: string;
	handle: string;
	action: string;
	handle_conflict: boolean;
	warnings?: string[];
	errors?: string[];
}

export interface ConfigBundlePreview {
	can_apply: boolean;
	/** null when validation fails before any resource is processed. */
	resources: ConfigBundleResourcePreview[] | null;
	secrets_required?: string[];
	warnings?: string[];
	errors?: string[];
}

export interface ConfigBundleAppliedAgent {
	id: string;
	handle: string;
	name: string;
}

export interface ConfigBundleAppliedAutomation {
	id: string;
	name: string;
}

export interface ConfigBundleApplyResult {
	agents: ConfigBundleAppliedAgent[] | null;
	automations?: ConfigBundleAppliedAutomation[] | null;
	secrets_required?: string[];
	llm_key_required?: string[];
}

/**
 * API client for the project configuration-bundle endpoints. Secrets never
 * travel in a bundle: only the names the importer must supply again.
 */
export class PacaAPIConfigBundleClient {
	private config: PacaConfig;

	constructor(config: PacaConfig) {
		this.config = config;
	}

	private async post(path: string, body: unknown): Promise<any> {
		const response = await fetch(`${this.config.baseURL}${path}`, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				...authHeader(this.config.apiKey),
			},
			body: JSON.stringify(body),
		});

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		const jsonResponse = await response.json();
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}
		return jsonResponse;
	}

	private path(projectId: string, action: string): string {
		return apiPath`/api/v1/projects/${projectId}/config-bundles/${action}`;
	}

	async exportBundle(
		projectId: string,
		input: { agentIds?: string[]; automationIds?: string[] },
	): Promise<ConfigBundle> {
		const body: Record<string, string[]> = {};
		if (input.agentIds?.length) body.agent_ids = input.agentIds;
		if (input.automationIds?.length) body.automation_ids = input.automationIds;
		return this.post(this.path(projectId, "export"), body);
	}

	async exportAgents(
		projectId: string,
		agentIds: string[],
	): Promise<ConfigBundle> {
		return this.exportBundle(projectId, { agentIds });
	}

	async preview(
		projectId: string,
		input: ConfigBundleImportInput,
	): Promise<ConfigBundlePreview> {
		return this.post(this.path(projectId, "preview"), input);
	}

	async apply(
		projectId: string,
		input: ConfigBundleImportInput,
	): Promise<ConfigBundleApplyResult> {
		return this.post(this.path(projectId, "apply"), input);
	}
}
